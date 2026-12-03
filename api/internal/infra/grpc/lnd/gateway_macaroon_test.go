package lnd_test

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	config "github.com/Lmare/lightning-playground"
	lnrpc "github.com/Lmare/lightning-playground/api/gRPC/github.com/lightningnetwork/lnd/lnrpc"
	peersrpc "github.com/Lmare/lightning-playground/api/gRPC/github.com/lightningnetwork/lnd/lnrpc/peersrpc"
	routerrpc "github.com/Lmare/lightning-playground/api/gRPC/github.com/lightningnetwork/lnd/lnrpc/routerrpc"
	"github.com/Lmare/lightning-playground/api/internal/business/lightning/domain"
	lnd "github.com/Lmare/lightning-playground/api/internal/infra/grpc/lnd"
	"github.com/Lmare/lightning-playground/api/internal/testsupport"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
)

// users-admin slice 1c: the macaroon the gateway authenticates with, from the actor of the context.
// The successful path of every route is covered by the integration tests.

const aliceID = "0b6f1c52-5d7f-4a3e-9a1b-000000000001"

// fakeStore is an in-memory lnd.MacaroonStore with failure injection.
type fakeStore struct {
	mu          sync.Mutex
	credentials map[string]lnd.NodeCredential
	nextKey     uint64
	calls       []string
	reserveErr  error
	saveErr     error
}

func newFakeStore() *fakeStore {
	return &fakeStore{credentials: map[string]lnd.NodeCredential{}, nextKey: 1000}
}

func (s *fakeStore) Reserve(_ context.Context, ownerID string, node domain.NodeID) (lnd.NodeCredential, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, "reserve")
	if s.reserveErr != nil {
		return lnd.NodeCredential{}, s.reserveErr
	}
	if found, ok := s.credentials[ownerID]; ok {
		found.Macaroon = bytes.Clone(found.Macaroon)
		return found, nil
	}
	created := lnd.NodeCredential{NodeID: node, RootKeyID: s.nextKey}
	s.nextKey++
	s.credentials[ownerID] = created
	return created, nil
}

func (s *fakeStore) Save(_ context.Context, ownerID string, rootKeyID uint64, macaroon []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, "save")
	if s.saveErr != nil {
		return s.saveErr
	}
	if found, ok := s.credentials[ownerID]; ok && found.RootKeyID == rootKeyID {
		found.Macaroon = bytes.Clone(macaroon)
		s.credentials[ownerID] = found
	}
	return nil
}

func (s *fakeStore) Delete(_ context.Context, ownerID string) (lnd.NodeCredential, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, "delete")
	found, ok := s.credentials[ownerID]
	delete(s.credentials, ownerID)
	return found, ok, nil
}

// DeleteStale knows nothing of ownership: the owner is taken to own the node asked for. The tests
// about former owners use testsupport.FakeMacaroonStore, which does.
func (s *fakeStore) DeleteStale(_ context.Context, ownerID string, node domain.NodeID) (lnd.NodeCredential, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, "deleteStale")
	found, ok := s.credentials[ownerID]
	if !ok || found.NodeID == node {
		return lnd.NodeCredential{}, false, nil
	}
	delete(s.credentials, ownerID)
	return found, true, nil
}

func (s *fakeStore) of(ownerID string) (lnd.NodeCredential, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	found, ok := s.credentials[ownerID]
	return found, ok
}

func (s *fakeStore) recorded() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.calls)
}

var _ lnd.MacaroonStore = (*fakeStore)(nil)

// sent is one RPC, with the connection of the client it was sent on.
type sent struct {
	method     string
	rootKeyID  uint64 // of BakeMacaroon and DeleteMacaroonID
	connection lnd.NodeConnection
}

// lndFake is a factory whose clients remember their connection, so that every RPC is known with the
// macaroon it was sent with.
type lndFake struct {
	mu          sync.Mutex
	connections []lnd.NodeConnection
	rpcs        []sent

	adminDialErr error
	bakeErr      error
	badMacaroon  *string // answered by BakeMacaroon instead of a valid one
	deleteErr    error
	beforeBake   func() // runs while the bake is in progress
	bakes        int
}

func (f *lndFake) NewClient(conn lnd.NodeConnection) (lnd.GrpcClient, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.connections = append(f.connections, conn)
	if f.adminDialErr != nil && conn.MacaroonPath != "" {
		return nil, f.adminDialErr
	}
	return &fakeClient{fake: f, connection: conn}, nil
}

func (f *lndFake) record(method string, rootKeyID uint64, conn lnd.NodeConnection) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rpcs = append(f.rpcs, sent{method: method, rootKeyID: rootKeyID, connection: conn})
}

func (f *lndFake) opened() []lnd.NodeConnection {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.connections)
}

func (f *lndFake) sentRPCs() []sent {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.rpcs)
}

// dataRPCs are the RPCs made for the actor: every one but baking and revoking.
func (f *lndFake) dataRPCs() []sent {
	var data []sent
	for _, r := range f.sentRPCs() {
		if r.method != "BakeMacaroon" && r.method != "DeleteMacaroonID" {
			data = append(data, r)
		}
	}
	return data
}

type fakeClient struct {
	fake       *lndFake
	connection lnd.NodeConnection
}

func (c *fakeClient) GetLightningClient() lnrpc.LightningClient           { return fakeLightning{c: c} }
func (c *fakeClient) GetRouterClient() routerrpc.RouterClient             { return fakeRouter{c: c} }
func (c *fakeClient) GetPeersClient() peersrpc.PeersClient                { return fakePeers{c: c} }
func (c *fakeClient) GetStateClient() lnrpc.StateClient                   { return nil }
func (c *fakeClient) GetWalletUnlockerClient() lnrpc.WalletUnlockerClient { return nil }
func (c *fakeClient) Close() error                                        { return nil }

func (c *fakeClient) record(method string) { c.fake.record(method, 0, c.connection) }

type fakeLightning struct {
	lnrpc.LightningClient
	c *fakeClient
}

func (l fakeLightning) BakeMacaroon(_ context.Context, in *lnrpc.BakeMacaroonRequest, _ ...grpc.CallOption) (*lnrpc.BakeMacaroonResponse, error) {
	f := l.c.fake
	f.record("BakeMacaroon", in.GetRootKeyId(), l.c.connection)
	if f.beforeBake != nil {
		f.beforeBake()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.bakeErr != nil {
		return nil, f.bakeErr
	}
	if f.badMacaroon != nil {
		return &lnrpc.BakeMacaroonResponse{Macaroon: *f.badMacaroon}, nil
	}
	f.bakes++
	return &lnrpc.BakeMacaroonResponse{Macaroon: hex.EncodeToString([]byte(fmt.Sprintf("baked-%d", f.bakes)))}, nil
}

func (l fakeLightning) DeleteMacaroonID(_ context.Context, in *lnrpc.DeleteMacaroonIDRequest, _ ...grpc.CallOption) (*lnrpc.DeleteMacaroonIDResponse, error) {
	l.c.fake.record("DeleteMacaroonID", in.GetRootKeyId(), l.c.connection)
	return &lnrpc.DeleteMacaroonIDResponse{Deleted: l.c.fake.deleteErr == nil}, l.c.fake.deleteErr
}

func (l fakeLightning) GetInfo(context.Context, *lnrpc.GetInfoRequest, ...grpc.CallOption) (*lnrpc.GetInfoResponse, error) {
	l.c.record("GetInfo")
	return &lnrpc.GetInfoResponse{}, nil
}

func (l fakeLightning) WalletBalance(context.Context, *lnrpc.WalletBalanceRequest, ...grpc.CallOption) (*lnrpc.WalletBalanceResponse, error) {
	l.c.record("WalletBalance")
	return &lnrpc.WalletBalanceResponse{}, nil
}

func (l fakeLightning) ChannelBalance(context.Context, *lnrpc.ChannelBalanceRequest, ...grpc.CallOption) (*lnrpc.ChannelBalanceResponse, error) {
	l.c.record("ChannelBalance")
	return &lnrpc.ChannelBalanceResponse{}, nil
}

func (l fakeLightning) ListChannels(context.Context, *lnrpc.ListChannelsRequest, ...grpc.CallOption) (*lnrpc.ListChannelsResponse, error) {
	l.c.record("ListChannels")
	return &lnrpc.ListChannelsResponse{}, nil
}

func (l fakeLightning) PendingChannels(context.Context, *lnrpc.PendingChannelsRequest, ...grpc.CallOption) (*lnrpc.PendingChannelsResponse, error) {
	l.c.record("PendingChannels")
	return &lnrpc.PendingChannelsResponse{}, nil
}

func (l fakeLightning) OpenChannelSync(context.Context, *lnrpc.OpenChannelRequest, ...grpc.CallOption) (*lnrpc.ChannelPoint, error) {
	l.c.record("OpenChannelSync")
	return &lnrpc.ChannelPoint{}, nil
}

func (l fakeLightning) CloseChannel(context.Context, *lnrpc.CloseChannelRequest, ...grpc.CallOption) (grpc.ServerStreamingClient[lnrpc.CloseStatusUpdate], error) {
	l.c.record("CloseChannel")
	return &testsupport.CloseStream{Updates: []*lnrpc.CloseStatusUpdate{
		{Update: &lnrpc.CloseStatusUpdate_ClosePending{ClosePending: &lnrpc.PendingUpdate{Txid: []byte{1}}}},
	}}, nil
}

func (l fakeLightning) ConnectPeer(context.Context, *lnrpc.ConnectPeerRequest, ...grpc.CallOption) (*lnrpc.ConnectPeerResponse, error) {
	l.c.record("ConnectPeer")
	return &lnrpc.ConnectPeerResponse{}, nil
}

func (l fakeLightning) AddInvoice(context.Context, *lnrpc.Invoice, ...grpc.CallOption) (*lnrpc.AddInvoiceResponse, error) {
	l.c.record("AddInvoice")
	return &lnrpc.AddInvoiceResponse{PaymentRequest: "lnbc1"}, nil
}

type fakeRouter struct {
	routerrpc.RouterClient
	c *fakeClient
}

func (r fakeRouter) EstimateRouteFee(context.Context, *routerrpc.RouteFeeRequest, ...grpc.CallOption) (*routerrpc.RouteFeeResponse, error) {
	r.c.record("EstimateRouteFee")
	return &routerrpc.RouteFeeResponse{}, nil
}

func (r fakeRouter) SendPaymentV2(context.Context, *routerrpc.SendPaymentRequest, ...grpc.CallOption) (grpc.ServerStreamingClient[lnrpc.Payment], error) {
	r.c.record("SendPaymentV2")
	return &testsupport.PaymentStream{}, nil
}

type fakePeers struct {
	peersrpc.PeersClient
	c *fakeClient
}

func (p fakePeers) UpdateNodeAnnouncement(context.Context, *peersrpc.NodeAnnouncementUpdateRequest, ...grpc.CallOption) (*peersrpc.NodeAnnouncementUpdateResponse, error) {
	p.c.record("UpdateNodeAnnouncement")
	return &peersrpc.NodeAnnouncementUpdateResponse{}, nil
}

func resolver() lnd.ConnectionResolver {
	return lnd.NewConfigConnectionResolver(&config.Config{NodeStorage: "/nodes/", LndNetwork: "simnet", LndDomain: "lnd.test"})
}

func gatewayWithStore(fake *lndFake, store lnd.MacaroonStore) *lnd.Gateway {
	return lnd.NewGateway(fake, resolver(), lnd.WithMacaroonStore(store))
}

// authenticated is every gateway operation needing a macaroon, on a given node.
var authenticated = map[string]func(ctx context.Context, g *lnd.Gateway, id domain.NodeID) error{
	"GetSummary": func(ctx context.Context, g *lnd.Gateway, id domain.NodeID) error {
		_, err := g.GetSummary(ctx, id)
		return err
	},
	"GetInfo": func(ctx context.Context, g *lnd.Gateway, id domain.NodeID) error {
		_, err := g.GetInfo(ctx, id)
		return err
	},
	"UpdateAppearance": func(ctx context.Context, g *lnd.Gateway, id domain.NodeID) error {
		return g.UpdateAppearance(ctx, id, "bob", "#000000")
	},
	"GetBalance": func(ctx context.Context, g *lnd.Gateway, id domain.NodeID) error {
		_, err := g.GetBalance(ctx, id)
		return err
	},
	"AddPeer": func(ctx context.Context, g *lnd.Gateway, id domain.NodeID) error {
		return g.AddPeer(ctx, id, domain.PeerAddress{PubKey: "02ab", Host: "h:9735"})
	},
	"OpenChannel": func(ctx context.Context, g *lnd.Gateway, id domain.NodeID) error {
		return g.OpenChannel(ctx, id, "02ab", 100000)
	},
	"ListChannels": func(ctx context.Context, g *lnd.Gateway, id domain.NodeID) error {
		_, err := g.ListChannels(ctx, id)
		return err
	},
	"CloseChannel": func(ctx context.Context, g *lnd.Gateway, id domain.NodeID) error {
		_, err := g.CloseChannel(ctx, id, domain.ChannelPoint{FundingTxID: "ab", OutputIndex: 0}, false)
		return err
	},
	"CreateInvoice": func(ctx context.Context, g *lnd.Gateway, id domain.NodeID) error {
		_, err := g.CreateInvoice(ctx, id, "memo", 10)
		return err
	},
	"PayInvoice": func(ctx context.Context, g *lnd.Gateway, id domain.NodeID) error {
		progress, err := g.PayInvoice(ctx, id, "lnbc1")
		if err == nil {
			return progress.Close()
		}
		return err
	},
}

func userOn(node domain.NodeID) context.Context {
	return domain.WithActor(context.Background(), domain.UserActor(aliceID, node))
}

// users-admin case 43: an actor who is not the owner of the node gets nowhere.
func TestActor_UserMayOnlyUseTheirOwnNode(t *testing.T) {
	actors := map[string]domain.Actor{
		"user of another node": domain.UserActor(aliceID, "lnd-2"),
		"user without a node":  domain.UserActor(aliceID, ""),
		"zero actor":           {},
	}
	for actorName, actor := range actors {
		for name, operation := range authenticated {
			t.Run(actorName+", "+name, func(t *testing.T) {
				fake, store := &lndFake{}, newFakeStore()
				ctx := domain.WithActor(context.Background(), actor)

				err := operation(ctx, gatewayWithStore(fake, store), "lnd-1")

				assert.ErrorIs(t, err, domain.ErrNodeForbidden)
				assert.Empty(t, fake.opened(), "no connection is asked for")
				assert.Empty(t, store.recorded(), "no credential is reserved")
			})
		}
	}
}

// users-admin case 40: without a baked macaroon the node is "not ready", never driven as admin.
func TestActor_BakeFailureNeverFallsBackToTheAdminMacaroon(t *testing.T) {
	empty, notHex := "", "not-hexadecimal"
	failures := map[string]func(f *lndFake){
		"BakeMacaroon fails":     func(f *lndFake) { f.bakeErr = errors.New("wallet locked") },
		"no admin connection":    func(f *lndFake) { f.adminDialErr = errors.New("no admin.macaroon yet") },
		"empty macaroon":         func(f *lndFake) { f.badMacaroon = &empty },
		"macaroon not in base16": func(f *lndFake) { f.badMacaroon = &notHex },
	}
	for failure, inject := range failures {
		for name, operation := range authenticated {
			t.Run(failure+", "+name, func(t *testing.T) {
				fake, store := &lndFake{}, newFakeStore()
				inject(fake)

				err := operation(userOn("lnd-1"), gatewayWithStore(fake, store), "lnd-1")

				assert.ErrorIs(t, err, domain.ErrWalletNotReady)
				assert.Empty(t, fake.dataRPCs(), "nothing is done for the user")
				for _, c := range fake.opened() {
					assert.NotEmpty(t, c.MacaroonPath, "only the bake connection: never one without a macaroon")
					assert.Empty(t, c.Macaroon)
				}
				assert.LessOrEqual(t, len(fake.opened()), 1, "only the bake connection")
				credential, _ := store.of(aliceID)
				assert.Empty(t, credential.Macaroon, "nothing unusable is stored")
			})
		}
	}
}

// users-admin 1c: a failing store never makes the gateway use the admin macaroon for the user.
func TestActor_StoreFailureNeverFallsBackToTheAdminMacaroon(t *testing.T) {
	for name, operation := range authenticated {
		t.Run("reserve, "+name, func(t *testing.T) {
			fake, store := &lndFake{}, newFakeStore()
			store.reserveErr = errors.New("database down")

			err := operation(userOn("lnd-1"), gatewayWithStore(fake, store), "lnd-1")

			assert.Error(t, err)
			assert.Empty(t, fake.opened(), "without a root key there is nothing to bake or to dial with")
		})
		t.Run("save, "+name, func(t *testing.T) {
			fake, store := &lndFake{}, newFakeStore()
			store.saveErr = errors.New("database down")

			// the operation may fail or go on with the macaroon just baked
			_ = operation(userOn("lnd-1"), gatewayWithStore(fake, store), "lnd-1")

			for _, r := range fake.dataRPCs() {
				assert.Empty(t, r.connection.MacaroonPath, r.method)
				assert.Equal(t, "baked-1", string(r.connection.Macaroon), r.method)
			}
		})
	}
}

// users-admin 1c: a gateway given no store refuses the users.
func TestActor_UserWithoutAStoreIsRefused(t *testing.T) {
	for name, operation := range authenticated {
		t.Run(name, func(t *testing.T) {
			fake := &lndFake{}

			err := operation(userOn("lnd-1"), lnd.NewGateway(fake, resolver()), "lnd-1")

			assert.Error(t, err)
			assert.Empty(t, fake.sentRPCs())
		})
	}
}

// users-admin 1c: a call made for nobody (system work) uses the admin macaroon.
func TestActor_NoActorUsesTheAdminMacaroon(t *testing.T) {
	fake, store := &lndFake{}, newFakeStore()

	_, err := gatewayWithStore(fake, store).GetInfo(context.Background(), "lnd-1")

	require.NoError(t, err)
	require.Len(t, fake.opened(), 1)
	assert.Equal(t, resolver().Resolve("lnd-1"), fake.opened()[0])
	assert.Empty(t, store.recorded())
}

// users-admin 1c, 2 replicas: both may bake at once, under one root key, so that one revocation
// ends both macaroons.
func TestActor_ReplicasBakeUnderTheSameRootKey(t *testing.T) {
	store := newFakeStore()
	var inside sync.WaitGroup
	inside.Add(2)
	bothBaking := func() {
		inside.Done()
		done := make(chan struct{})
		go func() { inside.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			assert.Fail(t, "the two instances never baked at the same time")
		}
	}
	replicas := []*lndFake{{beforeBake: bothBaking}, {beforeBake: bothBaking}}

	var calls sync.WaitGroup
	for _, fake := range replicas {
		calls.Add(1)
		go func() {
			defer calls.Done()
			_, err := gatewayWithStore(fake, store).GetInfo(userOn("lnd-1"), "lnd-1")
			assert.NoError(t, err)
		}()
	}
	calls.Wait()

	var keys []uint64
	for _, fake := range replicas {
		rpcs := fake.sentRPCs()
		require.Len(t, rpcs, 2)
		assert.Equal(t, "BakeMacaroon", rpcs[0].method)
		keys = append(keys, rpcs[0].rootKeyID)
		assert.Equal(t, "baked-1", string(rpcs[1].connection.Macaroon), "each uses a macaroon it can trust")
	}
	assert.Equal(t, keys[0], keys[1])
}

// users-admin 1c: a credential left for another node is revoked there before a new one is baked.
func TestActor_StaleCredentialIsRevokedFirst(t *testing.T) {
	for name, deleteErr := range map[string]error{
		"revoked":                  nil,
		"former node cannot do it": errors.New("node down"),
	} {
		t.Run(name, func(t *testing.T) {
			fake, store := &lndFake{deleteErr: deleteErr}, newFakeStore()
			stale, err := store.Reserve(context.Background(), aliceID, "lnd-2")
			require.NoError(t, err)
			require.NoError(t, store.Save(context.Background(), aliceID, stale.RootKeyID, []byte("stale-macaroon")))

			_, err = gatewayWithStore(fake, store).GetInfo(userOn("lnd-1"), "lnd-1")

			require.NoError(t, err)
			rpcs := fake.sentRPCs()
			require.Len(t, rpcs, 3)

			revoke, bake, call := rpcs[0], rpcs[1], rpcs[2]
			assert.Equal(t, "DeleteMacaroonID", revoke.method)
			assert.Equal(t, stale.RootKeyID, revoke.rootKeyID)
			assert.Equal(t, resolver().Resolve("lnd-2"), revoke.connection, "on the former node, as admin")

			assert.Equal(t, "BakeMacaroon", bake.method)
			assert.NotEqual(t, stale.RootKeyID, bake.rootKeyID)
			assert.Equal(t, resolver().Resolve("lnd-1"), bake.connection)

			assert.Equal(t, "GetInfo", call.method)
			assert.Equal(t, "baked-1", string(call.connection.Macaroon))
			assert.Empty(t, call.connection.MacaroonPath)

			kept, ok := store.of(aliceID)
			require.True(t, ok)
			assert.Equal(t, lnd.NodeCredential{NodeID: "lnd-1", RootKeyID: bake.rootKeyID, Macaroon: []byte("baked-1")}, kept)
		})
	}
}
