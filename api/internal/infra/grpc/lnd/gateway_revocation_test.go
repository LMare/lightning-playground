package lnd_test

import (
	"context"
	"testing"

	accountdomain "github.com/Lmare/lightning-playground/api/internal/business/account/domain"
	"github.com/Lmare/lightning-playground/api/internal/business/lightning/domain"
	lnd "github.com/Lmare/lightning-playground/api/internal/infra/grpc/lnd"
	"github.com/Lmare/lightning-playground/api/internal/testsupport"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// users-admin slice 1c: a request still carrying a node its user has lost. The router cannot observe
// these: it refuses a former node before the gateway, and a follow which is refused goes on silently.
// They use the store of the harness, which knows who owns which node, like the Postgres one.

// ownedStore returns that store, its accounts, and the id of an account owning lnd-1.
func ownedStore(t *testing.T) (*testsupport.FakeAccountRepository, *testsupport.FakeMacaroonStore, string) {
	t.Helper()
	accounts := testsupport.NewFakeAccountRepository()
	alice, err := accounts.Create(context.Background(),
		accountdomain.Account{Username: "alice", Role: accountdomain.RoleUser, NodeID: "lnd-1"})
	require.NoError(t, err)
	return accounts, testsupport.NewFakeMacaroonStore(accounts), alice.ID
}

// actingOn is the context of a request of the account, made while it owned the node.
func actingOn(ownerID string, node domain.NodeID) context.Context {
	return domain.WithActor(context.Background(), domain.UserActor(ownerID, node))
}

func methodsOf(rpcs []sent) []string {
	var methods []string
	for _, r := range rpcs {
		methods = append(methods, r.method)
	}
	return methods
}

// users-admin 1c: LND creates a deleted root key again when a bake ends after its revocation: the
// key is deleted once more, and the macaroon is neither used nor kept.
func TestActor_AccessRevokedDuringABakeIsRefused(t *testing.T) {
	changes := map[string]struct {
		nodeAfter     string
		reservedAgain bool // another request reserves a new credential before the bake ends
	}{
		"node taken away":  {nodeAfter: ""},
		"node saved again": {nodeAfter: "lnd-1", reservedAgain: true},
	}
	for change, c := range changes {
		for name, operation := range authenticated {
			t.Run(change+", "+name, func(t *testing.T) {
				ctx := context.Background()
				accounts, store, alice := ownedStore(t)
				fake := &lndFake{}
				gateway := gatewayWithStore(fake, store)
				var renewed lnd.NodeCredential
				fake.beforeBake = func() {
					assert.NoError(t, accounts.AssignNode(ctx, alice, c.nodeAfter))
					assert.NoError(t, gateway.RevokeAccess(ctx, alice))
					if c.reservedAgain {
						var err error
						renewed, err = store.Reserve(ctx, alice, "lnd-1")
						assert.NoError(t, err)
					}
				}

				err := operation(actingOn(alice, "lnd-1"), gateway, "lnd-1")

				assert.ErrorIs(t, err, domain.ErrNodeForbidden)
				rpcs := fake.sentRPCs()
				require.Equal(t, []string{"BakeMacaroon", "DeleteMacaroonID", "DeleteMacaroonID"}, methodsOf(rpcs),
					"revoked during the bake and once more after it, with nothing done for the user")
				for _, r := range rpcs {
					assert.Equal(t, rpcs[0].rootKeyID, r.rootKeyID, r.method)
					assert.Equal(t, resolver().Resolve("lnd-1"), r.connection, "%s: as admin, on that node", r.method)
				}
				assert.Len(t, fake.opened(), 3, "no connection for the user")

				kept, found, err := store.Delete(ctx, alice)
				require.NoError(t, err)
				assert.Equal(t, c.reservedAgain, found)
				assert.Equal(t, renewed, kept, "nothing of the revoked bake is stored")
			})
		}
	}
}

// users-admin 1c: a request still on the former node of its account bakes nothing and creates no
// credential, and neither removes nor revokes the credential of the new node.
func TestActor_FormerNodeIsRefused(t *testing.T) {
	changes := map[string]struct {
		nodeAfter     string
		usedNodeAfter bool // the account has a macaroon on its new node
	}{
		"node taken away":                 {nodeAfter: ""},
		"moved, with a macaroon on lnd-2": {nodeAfter: "lnd-2", usedNodeAfter: true},
	}
	for change, c := range changes {
		for name, operation := range authenticated {
			t.Run(change+", "+name, func(t *testing.T) {
				ctx := context.Background()
				accounts, store, alice := ownedStore(t)
				require.NoError(t, accounts.AssignNode(ctx, alice, c.nodeAfter))
				var current lnd.NodeCredential
				if c.usedNodeAfter {
					reserved, err := store.Reserve(ctx, alice, "lnd-2")
					require.NoError(t, err)
					require.NoError(t, store.Save(ctx, alice, reserved.RootKeyID, []byte("macaroon-of-lnd-2")))
					current, err = store.Reserve(ctx, alice, "lnd-2")
					require.NoError(t, err)
				}
				fake := &lndFake{}

				err := operation(actingOn(alice, "lnd-1"), gatewayWithStore(fake, store), "lnd-1")

				assert.ErrorIs(t, err, domain.ErrNodeForbidden)
				assert.Empty(t, fake.opened(), "nothing is baked, revoked or done on any node")
				kept, found, err := store.Delete(ctx, alice)
				require.NoError(t, err)
				assert.Equal(t, c.usedNodeAfter, found)
				assert.Equal(t, current, kept)
			})
		}
	}
}
