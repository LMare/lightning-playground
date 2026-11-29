package integration

import (
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	lnrpc "github.com/Lmare/lightning-playground/api/gRPC/github.com/lightningnetwork/lnd/lnrpc"
	peersrpc "github.com/Lmare/lightning-playground/api/gRPC/github.com/lightningnetwork/lnd/lnrpc/peersrpc"
	routerrpc "github.com/Lmare/lightning-playground/api/gRPC/github.com/lightningnetwork/lnd/lnrpc/routerrpc"
	lnd "github.com/Lmare/lightning-playground/api/internal/infra/grpc/lnd"
	"github.com/Lmare/lightning-playground/api/internal/testsupport"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

// users-admin slice 1c: helpers telling which macaroon each call to a node is made with.

const lnd2Address = "lnd-2.lnd.test:10009"

// openedConnections are the connections the gateway asked for, read under the lock of the factory:
// a follow goroutine may be opening one.
func openedConnections(h *testsupport.TestHarness) []lnd.NodeConnection {
	return h.GrpcFactory.Opened()
}

// macaroonOf is the macaroon a connection carries as bytes, nil when it carries none.
func macaroonOf(c lnd.NodeConnection) []byte { return c.Macaroon }

// credential is what a connection authenticates with.
type credential string

const (
	noMacaroon    credential = "none"          // State and WalletUnlocker
	adminMacaroon credential = "admin"         // the admin.macaroon file of the node
	userMacaroon  credential = "user"          // baked bytes, and no file
	otherMacaroon credential = "anything else" // never expected
)

func credentialOf(c lnd.NodeConnection) credential {
	bytes := macaroonOf(c)
	switch {
	case len(bytes) > 0 && c.MacaroonPath == "":
		return userMacaroon
	case len(bytes) == 0 && c.MacaroonPath == "":
		return noMacaroon
	case len(bytes) == 0 && strings.HasSuffix(c.MacaroonPath, "/admin.macaroon"):
		return adminMacaroon
	default:
		return otherMacaroon
	}
}

func connectionsWith(h *testsupport.TestHarness, kind credential) []lnd.NodeConnection {
	var found []lnd.NodeConnection
	for _, c := range openedConnections(h) {
		if credentialOf(c) == kind {
			found = append(found, c)
		}
	}
	return found
}

func lastConnection(h *testsupport.TestHarness) lnd.NodeConnection {
	all := openedConnections(h)
	if len(all) == 0 {
		return lnd.NodeConnection{}
	}
	return all[len(all)-1]
}

// bakeCall is one BakeMacaroon call, and what it answered.
type bakeCall struct {
	rootKeyID     uint64
	permissions   []string // "entity:action"
	allowExternal bool
	macaroon      []byte // nil when the bake failed
	connection    lnd.NodeConnection
}

// deleteCall is one DeleteMacaroonID call.
type deleteCall struct {
	rootKeyID  uint64
	connection lnd.NodeConnection
}

// bakery plays BakeMacaroon and DeleteMacaroonID. Every successful bake gives a new macaroon.
type bakery struct {
	mu        sync.Mutex
	bakes     []bakeCall
	deletions []deleteCall
}

type bakeryBehaviour struct {
	failedBakes int // how many bakes fail before they succeed; negative: all of them
	deleteErr   error
}

func newBakery(h *testsupport.TestHarness) *bakery { return newBakeryWith(h, bakeryBehaviour{}) }

func newBakeryWith(h *testsupport.TestHarness, behaviour bakeryBehaviour) *bakery {
	b := &bakery{}
	record := func(args mock.Arguments, macaroon []byte) {
		request := args.Get(1).(*lnrpc.BakeMacaroonRequest)
		call := bakeCall{rootKeyID: request.GetRootKeyId(), allowExternal: request.GetAllowExternalPermissions(),
			macaroon: macaroon, connection: lastConnection(h)}
		for _, p := range request.GetPermissions() {
			call.permissions = append(call.permissions, p.GetEntity()+":"+p.GetAction())
		}
		b.bakes = append(b.bakes, call)
	}
	if behaviour.failedBakes != 0 {
		failing := h.GrpcFactory.Lightning.On("BakeMacaroon", mock.Anything, mock.Anything).
			Run(func(args mock.Arguments) {
				b.mu.Lock()
				defer b.mu.Unlock()
				record(args, nil)
			}).
			Return(nil, errors.New("wallet locked, cannot bake"))
		if behaviour.failedBakes > 0 {
			failing.Times(behaviour.failedBakes)
		} else {
			failing.Maybe()
		}
	}
	if behaviour.failedBakes >= 0 {
		response := &lnrpc.BakeMacaroonResponse{}
		h.GrpcFactory.Lightning.On("BakeMacaroon", mock.Anything, mock.Anything).
			Run(func(args mock.Arguments) {
				b.mu.Lock()
				defer b.mu.Unlock()
				macaroon := []byte(fmt.Sprintf("user-macaroon-%d", len(b.bakes)+1))
				record(args, macaroon)
				response.Macaroon = hex.EncodeToString(macaroon) // LND answers in hex
			}).
			Return(response, nil).Maybe()
	}
	h.GrpcFactory.Lightning.On("DeleteMacaroonID", mock.Anything, mock.Anything).
		Run(func(args mock.Arguments) {
			b.mu.Lock()
			defer b.mu.Unlock()
			request := args.Get(1).(*lnrpc.DeleteMacaroonIDRequest)
			b.deletions = append(b.deletions, deleteCall{rootKeyID: request.GetRootKeyId(), connection: lastConnection(h)})
		}).
		Return(&lnrpc.DeleteMacaroonIDResponse{Deleted: behaviour.deleteErr == nil}, behaviour.deleteErr).Maybe()
	return b
}

func (b *bakery) baked() []bakeCall {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.bakes)
}

func (b *bakery) deleted() []deleteCall {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.deletions)
}

// dataCall is one call of an authenticated RPC, and the connection opened for it.
type dataCall struct {
	method     string
	connection lnd.NodeConnection
}

// nodeCalls records every authenticated RPC the application makes, baking and revoking aside.
type nodeCalls struct {
	mu    sync.Mutex
	calls []dataCall
}

func (n *nodeCalls) all() []dataCall {
	n.mu.Lock()
	defer n.mu.Unlock()
	return slices.Clone(n.calls)
}

func (n *nodeCalls) methods() []string {
	var names []string
	for _, c := range n.all() {
		names = append(names, c.method)
	}
	return names
}

// usableNodes makes every node ready and every authenticated RPC succeed, recording each one.
func usableNodes(h *testsupport.TestHarness) *nodeCalls {
	calls := &nodeCalls{}
	h.GrpcFactory.State.On("GetState", mock.Anything, mock.Anything).
		Return(&lnrpc.GetStateResponse{State: lnrpc.WalletState_SERVER_ACTIVE}, nil).Maybe()

	on := func(target *mock.Mock, method string, response any) {
		target.On(method, mock.Anything, mock.Anything).
			Run(func(mock.Arguments) {
				connection := lastConnection(h)
				calls.mu.Lock()
				defer calls.mu.Unlock()
				calls.calls = append(calls.calls, dataCall{method: method, connection: connection})
			}).
			Return(response, nil).Maybe()
	}
	lightning := &h.GrpcFactory.Lightning.Mock
	on(lightning, "GetInfo", &lnrpc.GetInfoResponse{Alias: "alice", Color: "#ff0000"})
	on(lightning, "WalletBalance", &lnrpc.WalletBalanceResponse{ConfirmedBalance: 1000})
	on(lightning, "ChannelBalance", &lnrpc.ChannelBalanceResponse{})
	on(lightning, "ListChannels", &lnrpc.ListChannelsResponse{Channels: []*lnrpc.Channel{
		{Active: true, ChannelPoint: chTx1 + ":0", RemotePubkey: "02ab", Capacity: 100000},
	}})
	on(lightning, "PendingChannels", &lnrpc.PendingChannelsResponse{})
	on(lightning, "OpenChannelSync", &lnrpc.ChannelPoint{})
	on(lightning, "CloseChannel", &testsupport.CloseStream{Updates: []*lnrpc.CloseStatusUpdate{
		{Update: &lnrpc.CloseStatusUpdate_ClosePending{ClosePending: &lnrpc.PendingUpdate{Txid: []byte{1, 2}}}},
	}})
	on(lightning, "ConnectPeer", &lnrpc.ConnectPeerResponse{})
	on(lightning, "AddInvoice", &lnrpc.AddInvoiceResponse{PaymentRequest: "lnbc1invoice"})
	on(&h.GrpcFactory.Router.Mock, "EstimateRouteFee", &routerrpc.RouteFeeResponse{RoutingFeeMsat: 1000})
	on(&h.GrpcFactory.Router.Mock, "SendPaymentV2", successfulPayment())
	on(&h.GrpcFactory.Peers.Mock, "UpdateNodeAnnouncement", &peersrpc.NodeAnnouncementUpdateResponse{})
	return calls
}

// drivenRoute is a route that reaches a node with a macaroon, and the RPCs it makes there.
type drivenRoute struct {
	appRoute
	rpcs []string
}

// drivenRoutes is every route of a user's node using a macaroon in the request itself; the wallet
// ones (create, unlock) only use it in the follow they start.
func drivenRoutes(t *testing.T, node string) []drivenRoute {
	t.Helper()
	rpcs := map[string][]string{
		"GET /node/panel":                      {"GetInfo"},
		"GET /api/v1/lightning/balance":        {"WalletBalance", "ChannelBalance"},
		"GET /api/v1/lightning/channels":       {"ListChannels", "PendingChannels"},
		"GET /api/v1/lightning/nodeInfo":       {"GetInfo"},
		"GET /api/v1/lightning/uri":            {"GetInfo"},
		"PUT /api/v1/lightning/alias":          {"UpdateNodeAnnouncement"},
		"POST /api/v1/lightning/channel":       {"OpenChannelSync"},
		"POST /api/v1/lightning/channel/close": {"ListChannels", "PendingChannels", "CloseChannel"},
		"POST /api/v1/lightning/invoice":       {"AddInvoice"},
		"POST /api/v1/lightning/payment":       {"EstimateRouteFee", "SendPaymentV2"},
		"POST /api/v1/lightning/peer":          {"ConnectPeer"},
	}
	walletRoutes := []string{"POST " + walletCreatePath, "POST " + unlockPath}

	var routes []drivenRoute
	for _, r := range nodeRoutes(node) {
		if slices.Contains(walletRoutes, r.name()) {
			continue
		}
		require.Contains(t, rpcs, r.name(), "say which RPCs this node route makes")
		routes = append(routes, drivenRoute{r, rpcs[r.name()]})
	}
	return append(routes, drivenRoute{appRoute{http.MethodGet, nodesPath, nil}, []string{"GetInfo"}})
}

const (
	nodesPath    = "/api/v1/lightning/nodes"
	nodeInfoPath = "/api/v1/lightning/nodeInfo"
)

func adminMacaroonPathOf(node string) string {
	return "testdata/nodes/" + node + "/data/chain/bitcoin/simnet/admin.macaroon"
}

// callNode reads the info of the node as the account of the cookie, and returns the connection the
// GetInfo call was made on.
func callNode(t *testing.T, h *testsupport.TestHarness, calls *nodeCalls, cookie *http.Cookie, node string) lnd.NodeConnection {
	t.Helper()
	before := len(calls.all())
	rr := send(h, http.MethodGet, nodeInfoPath+"?id="+node, nil, withCookies(cookie))
	require.Equal(t, http.StatusOK, rr.Code, "info of %s: %s", node, rr.Body.String())
	after := calls.all()
	require.Len(t, after, before+1, "one GetInfo call")
	return after[before].connection
}

// assertUsesBaked checks that the connection carries the macaroon of that bake, to its node.
func assertUsesBaked(t *testing.T, connection lnd.NodeConnection, bake bakeCall, address string) {
	t.Helper()
	require.Equal(t, userMacaroon, credentialOf(connection), "baked bytes and no macaroon file, got %+v", connection)
	assert.Equal(t, bake.macaroon, macaroonOf(connection))
	assert.Equal(t, address, connection.Address)
}

// serverAs serves the application on a real listener to a client signed in with the cookie.
func serverAs(t *testing.T, h *testsupport.TestHarness, cookie *http.Cookie) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(h.Router)
	t.Cleanup(srv.Close)
	jar, err := cookiejar.New(nil)
	require.NoError(t, err)
	base, err := url.Parse(srv.URL)
	require.NoError(t, err)
	jar.SetCookies(base, []*http.Cookie{{Name: cookie.Name, Value: cookie.Value, Path: "/"}})
	srv.Client().Jar = jar
	return srv
}

// awaitToast reads the stream up to the next toast, which ends a follow: "message" once the node
// is ready, "error" when it is not.
func awaitToast(t *testing.T, c *sseClient) sseEvent {
	t.Helper()
	deadline := time.After(10 * time.Second)
	for {
		select {
		case e := <-c.events:
			if e.Name == "message" || e.Name == "error" {
				return e
			}
		case <-deadline:
			require.FailNow(t, "the follow did not end", "client %s", c.name)
			return sseEvent{}
		}
	}
}

// assertNoMacaroonIn checks that the text shows the macaroon in none of its usual spellings.
func assertNoMacaroonIn(t *testing.T, text string, macaroon []byte, msg string) {
	t.Helper()
	for _, spelling := range []string{
		string(macaroon),
		hex.EncodeToString(macaroon),
		strings.ToUpper(hex.EncodeToString(macaroon)),
		fmt.Sprint(macaroon),
		base64Of(macaroon),
	} {
		assert.NotContains(t, text, spelling, msg)
	}
}
