package integration

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	lnrpc "github.com/Lmare/lightning-playground/api/gRPC/github.com/lightningnetwork/lnd/lnrpc"
	accountdomain "github.com/Lmare/lightning-playground/api/internal/business/account/domain"
	"github.com/Lmare/lightning-playground/api/internal/testsupport"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

// users-admin slice 1c: a user's requests reach their node with a macaroon baked for them, never
// with admin.macaroon, which only serves to bake and to revoke it.

func base64Of(b []byte) string { return base64.StdEncoding.EncodeToString(b) }

// users-admin case 38: every route a user can drive their node with uses the baked macaroon.
func TestMacaroon_UserRequestsUseTheBakedMacaroon(t *testing.T) {
	for _, r := range drivenRoutes(t, "lnd-1") {
		t.Run(r.name(), func(t *testing.T) {
			h := testsupport.NewTestHarness()
			knownNodes(h, "lnd-0", "lnd-1")
			calls := usableNodes(h)
			bakery := newBakery(h)
			cookie := h.LoginAs(accountdomain.RoleUser, "lnd-1")

			rr := send(h, r.method, r.path, r.form, withCookies(cookie))

			assert.Less(t, rr.Code, http.StatusBadRequest, rr.Body.String())
			assert.Subset(t, calls.methods(), r.rpcs, "the route reaches the node")
			bakes := bakery.baked()
			require.Len(t, bakes, 1, "one bake")
			for _, call := range calls.all() {
				t.Run(call.method, func(t *testing.T) { assertUsesBaked(t, call.connection, bakes[0], lnd1Address) })
			}
			assert.Len(t, connectionsWith(h, adminMacaroon), len(bakes), "admin.macaroon only serves to bake")
			assert.Empty(t, connectionsWith(h, otherMacaroon))
			for _, c := range openedConnections(h) {
				assert.Equal(t, lnd1Address, c.Address)
			}
		})
	}
}

// users-admin case 39: baked once, with an own root key and fewer rights, then reused.
func TestMacaroon_IsBakedOnceWithFewerRights(t *testing.T) {
	h := testsupport.NewTestHarness()
	calls := usableNodes(h)
	bakery := newBakery(h)
	h.CreateAccount("alice", userPassword, accountdomain.RoleUser, "lnd-1")

	first := callNode(t, h, calls, loginCookie(t, h, "alice", userPassword), "lnd-1")

	bakes := bakery.baked()
	require.Len(t, bakes, 1)
	bake := bakes[0]
	assert.GreaterOrEqual(t, bake.rootKeyID, uint64(1000), "the default root key 0 cannot be revoked")
	assert.Equal(t, adminMacaroon, credentialOf(bake.connection), "baking needs the admin macaroon")
	assert.Equal(t, adminMacaroonPathOf("lnd-1"), bake.connection.MacaroonPath)
	assert.Equal(t, lnd1Address, bake.connection.Address, "baked by the node it is used on")
	assert.False(t, bake.allowExternal)
	// the ceiling: no macaroon, signer or uri permission, nor anything else
	assert.Subset(t, []string{
		"info:read", "onchain:read", "onchain:write", "offchain:read", "offchain:write",
		"invoices:read", "invoices:write", "peers:read", "peers:write", "address:read", "address:write",
	}, bake.permissions)
	// the floor: what LND asks for the RPCs of the panel
	assert.Subset(t, bake.permissions, []string{
		"info:read", "onchain:read", "onchain:write", "offchain:read", "offchain:write", "invoices:write", "peers:write",
	})
	assertUsesBaked(t, first, bake, lnd1Address)

	// another session of the same account
	admins := len(connectionsWith(h, adminMacaroon))
	second := callNode(t, h, calls, loginCookie(t, h, "alice", userPassword), "lnd-1")

	assert.Len(t, bakery.baked(), 1, "no second bake")
	assert.Len(t, connectionsWith(h, adminMacaroon), admins, "the stored macaroon needs no admin connection")
	assertUsesBaked(t, second, bake, lnd1Address)
}

// users-admin 1c: each account has its own macaroon and root key.
func TestMacaroon_EveryUserHasTheirOwn(t *testing.T) {
	h := testsupport.NewTestHarness()
	calls := usableNodes(h)
	bakery := newBakery(h)
	alice := h.LoginAs(accountdomain.RoleUser, "lnd-1")
	bob := h.LoginAs(accountdomain.RoleUser, "lnd-2")

	callNode(t, h, calls, alice, "lnd-1")
	callNode(t, h, calls, bob, "lnd-2")
	aliceAgain := callNode(t, h, calls, alice, "lnd-1")
	bobAgain := callNode(t, h, calls, bob, "lnd-2")

	bakes := bakery.baked()
	require.Len(t, bakes, 2)
	assert.NotEqual(t, bakes[0].rootKeyID, bakes[1].rootKeyID)
	assertUsesBaked(t, aliceAgain, bakes[0], lnd1Address)
	assertUsesBaked(t, bobAgain, bakes[1], lnd2Address)
}

// users-admin case 40: when no macaroon can be baked, no route falls back to admin.macaroon.
func TestMacaroon_BakeFailureNeverFallsBackToTheAdminMacaroon(t *testing.T) {
	for kind, options := range clientKinds {
		for _, r := range drivenRoutes(t, "lnd-1") {
			t.Run(kind+" "+r.name(), func(t *testing.T) {
				h := testsupport.NewTestHarness()
				knownNodes(h, "lnd-1")
				calls := usableNodes(h)
				bakery := newBakeryWith(h, bakeryBehaviour{failedBakes: -1})
				cookie := h.LoginAs(accountdomain.RoleUser, "lnd-1")

				rr := send(h, r.method, r.path, r.form, append(options, withCookies(cookie))...)

				assert.Empty(t, calls.methods(), "no RPC is made for the user")
				assert.NotEmpty(t, bakery.baked(), "a bake was tried")
				assert.Len(t, connectionsWith(h, adminMacaroon), len(bakery.baked()), "admin.macaroon only serves to bake")
				assert.Empty(t, connectionsWith(h, userMacaroon))
				assert.Empty(t, connectionsWith(h, otherMacaroon))
				assert.Empty(t, rr.Header().Get("HX-Trigger"), "nothing succeeded")

				switch {
				case r.path == nodesPath:
					assert.Equal(t, http.StatusOK, rr.Code, "the node stays listed")
					assert.Contains(t, rr.Body.String(), "lnd-1")
					assert.NotContains(t, rr.Body.String(), "alice", "no alias without GetInfo")
				case strings.HasPrefix(r.path, "/node/panel"):
					require.Equal(t, http.StatusOK, rr.Code)
					if kind == "htmx" {
						unavailable := one(t, parseHTML(t, rr.Body.String()), withID("node-unavailable"), "#node-unavailable")
						assert.Equal(t, "starting", valueOf(unavailable, "data-availability"))
					}
				case kind == "htmx":
					assertToast(t, rr, "error")
				default:
					assert.GreaterOrEqual(t, rr.Code, http.StatusBadRequest)
				}
			})
		}
	}
}

// users-admin case 40: the failure is the "node not ready" one, and the next request bakes again.
func TestMacaroon_BakeFailureIsNotReadyAndIsRetried(t *testing.T) {
	h := testsupport.NewTestHarness()
	calls := usableNodes(h)
	bakery := newBakeryWith(h, bakeryBehaviour{failedBakes: 2})
	cookie := h.LoginAs(accountdomain.RoleUser, "lnd-1")
	balance := func(options ...requestOption) int {
		rr := send(h, http.MethodGet, balancePath+"?id=lnd-1", nil, append(options, withCookies(cookie))...)
		if len(options) > 0 {
			assertToast(t, rr, "error")
		}
		return rr.Code
	}

	// the balance route answers 400 to a node that is not ready, 500 to other failures
	assert.Equal(t, http.StatusBadRequest, balance())
	balance(asHTMX())
	assert.Empty(t, calls.methods())

	assert.Equal(t, http.StatusOK, balance())

	bakes := bakery.baked()
	require.Len(t, bakes, 3)
	assert.Equal(t, bakes[0].rootKeyID, bakes[2].rootKeyID, "the account keeps its reserved root key")
	require.NotEmpty(t, calls.all())
	for _, call := range calls.all() {
		assertUsesBaked(t, call.connection, bakes[2], lnd1Address)
	}
}

// users-admin 1c: users never see their macaroon, and it is never logged.
func TestMacaroon_IsNeverShownNorLogged(t *testing.T) {
	h := testsupport.NewTestHarness()
	knownNodes(h, "lnd-0", "lnd-1")
	h.GrpcFactory.Lightning.On("ListChannels", mock.Anything, mock.Anything).Return(nil, errors.New("permission denied"))
	usableNodes(h)
	bakery := newBakery(h)
	cookie := h.LoginAs(accountdomain.RoleUser, "lnd-1")
	var responses []string

	output := captureOutput(t, func() {
		for _, path := range []string{
			nodeInfoPath + "?id=lnd-1", channelsPath + "?id=lnd-1", balancePath + "?id=lnd-1", nodesPath, "/node/panel?id=lnd-1",
		} {
			for _, options := range clientKinds {
				rr := send(h, http.MethodGet, path, nil, append(options, withCookies(cookie))...)
				responses = append(responses, fmt.Sprint(rr.Header(), rr.Body.String()))
			}
		}
		for _, path := range []string{adminUsersPath, accountsPath} {
			rr := doHTMX(h, http.MethodGet, path, nil)
			responses = append(responses, fmt.Sprint(rr.Header(), rr.Body.String()))
		}
	})

	bakes := bakery.baked()
	require.Len(t, bakes, 1)
	assertNoMacaroonIn(t, output, bakes[0].macaroon, "logs")
	for i, response := range responses {
		assertNoMacaroonIn(t, response, bakes[0].macaroon, fmt.Sprintf("response %d", i))
	}
}

// revocationFixture has alice on lnd-1, who has already used her node.
type revocationFixture struct {
	h      *testsupport.TestHarness
	calls  *nodeCalls
	bakery *bakery
	alice  accountdomain.Account
	cookie *http.Cookie
}

func newRevocationFixture(t *testing.T, behaviour bakeryBehaviour) revocationFixture {
	t.Helper()
	h := testsupport.NewTestHarness()
	knownNodes(h, "lnd-0", "lnd-1", "lnd-2", "lnd-3")
	f := revocationFixture{h: h, calls: usableNodes(h), bakery: newBakeryWith(h, behaviour)}
	f.alice = h.CreateAccount("alice", userPassword, accountdomain.RoleUser, "lnd-1")
	f.cookie = loginCookie(t, h, "alice", userPassword)
	callNode(t, h, f.calls, f.cookie, "lnd-1")
	require.Len(t, f.bakery.baked(), 1)
	return f
}

func (f revocationFixture) assign(t *testing.T, nodeID string, options ...requestOption) {
	t.Helper()
	rr := send(f.h, http.MethodPut, assignPath, assignForm(f.alice.ID, nodeID), append(options, withCookies(f.h.AdminCookie()))...)
	assertAccepted(t, rr, "assignment of "+nodeID)
	require.Equal(t, nodeID, requireAccount(t, f.h, "alice").NodeID)
}

// users-admin case 41: unassigning a node revokes the macaroon of the user.
func TestMacaroon_UnassigningRevokesIt(t *testing.T) {
	for kind, options := range clientKinds {
		t.Run(kind, func(t *testing.T) {
			f := newRevocationFixture(t, bakeryBehaviour{})
			first := f.bakery.baked()[0]

			f.assign(t, "", options...)

			deletions := f.bakery.deleted()
			require.Len(t, deletions, 1)
			assert.Equal(t, first.rootKeyID, deletions[0].rootKeyID)
			assert.Equal(t, adminMacaroon, credentialOf(deletions[0].connection))
			assert.Equal(t, lnd1Address, deletions[0].connection.Address, "revoked on its node")

			opened := len(openedConnections(f.h))
			forbidden := send(f.h, http.MethodGet, nodeInfoPath+"?id=lnd-1", nil, withCookies(f.cookie))
			assert.Equal(t, http.StatusForbidden, forbidden.Code)
			assert.Len(t, openedConnections(f.h), opened, "no node is reached")

			f.assign(t, "lnd-1", options...)
			used := callNode(t, f.h, f.calls, f.cookie, "lnd-1")

			bakes := f.bakery.baked()
			require.Len(t, bakes, 2, "a revoked macaroon is not reused")
			assert.NotEqual(t, first.rootKeyID, bakes[1].rootKeyID, "a revoked root key is not reused")
			assertUsesBaked(t, used, bakes[1], lnd1Address)
			assert.Len(t, f.bakery.deleted(), 1, "nothing left to revoke on the reassignment")
		})
	}
}

// users-admin case 41: moving a user to another node revokes the macaroon of the former one.
func TestMacaroon_MovingToAnotherNodeRevokesIt(t *testing.T) {
	f := newRevocationFixture(t, bakeryBehaviour{})
	first := f.bakery.baked()[0]

	f.assign(t, "lnd-2")

	deletions := f.bakery.deleted()
	require.Len(t, deletions, 1)
	assert.Equal(t, first.rootKeyID, deletions[0].rootKeyID)
	assert.Equal(t, lnd1Address, deletions[0].connection.Address, "revoked on the former node")

	used := callNode(t, f.h, f.calls, f.cookie, "lnd-2")

	bakes := f.bakery.baked()
	require.Len(t, bakes, 2)
	assert.NotEqual(t, first.rootKeyID, bakes[1].rootKeyID)
	assert.Equal(t, lnd2Address, bakes[1].connection.Address)
	assertUsesBaked(t, used, bakes[1], lnd2Address)
}

// users-admin case 41: a node that cannot revoke does not block the unassignment, and the
// macaroon is forgotten all the same.
func TestMacaroon_UnassigningSucceedsWhenLNDCannotRevoke(t *testing.T) {
	for name, c := range map[string]struct {
		deleteErr   error
		unreachable bool
	}{
		"DeleteMacaroonID fails": {deleteErr: errors.New("wallet locked")},
		"node unreachable":       {unreachable: true},
	} {
		for kind, options := range clientKinds {
			t.Run(name+", "+kind, func(t *testing.T) {
				f := newRevocationFixture(t, bakeryBehaviour{deleteErr: c.deleteErr})
				if c.unreachable {
					f.h.GrpcFactory.Err = assert.AnError
				}

				f.assign(t, "", options...)

				if !c.unreachable {
					assert.Len(t, f.bakery.deleted(), 1, "the revocation was tried")
				}
				f.h.GrpcFactory.Err = nil
				f.assign(t, "lnd-1")
				used := callNode(t, f.h, f.calls, f.cookie, "lnd-1")

				bakes := f.bakery.baked()
				require.Len(t, bakes, 2, "the former macaroon is not reused")
				assert.NotEqual(t, bakes[0].rootKeyID, bakes[1].rootKeyID)
				assertUsesBaked(t, used, bakes[1], lnd1Address)
			})
		}
	}
}

// users-admin case 41: only the account whose node changes is revoked, and only when it changes.
func TestMacaroon_RevocationIsLimitedToTheChangedAccount(t *testing.T) {
	t.Run("another user keeps theirs", func(t *testing.T) {
		f := newRevocationFixture(t, bakeryBehaviour{})
		bob := f.h.LoginAs(accountdomain.RoleUser, "lnd-2")
		callNode(t, f.h, f.calls, bob, "lnd-2")

		f.assign(t, "")
		used := callNode(t, f.h, f.calls, bob, "lnd-2")

		bakes := f.bakery.baked()
		require.Len(t, bakes, 2)
		deletions := f.bakery.deleted()
		require.Len(t, deletions, 1)
		assert.Equal(t, bakes[0].rootKeyID, deletions[0].rootKeyID)
		assertUsesBaked(t, used, bakes[1], lnd2Address)
	})

	t.Run("a refused assignment revokes nothing", func(t *testing.T) {
		f := newRevocationFixture(t, bakeryBehaviour{})
		f.h.CreateAccount("bob", userPassword, accountdomain.RoleUser, "lnd-2")

		for _, nodeID := range []string{"lnd-2", "lnd-0", "lnd-9"} {
			assertRejected(t, f.h, appRoute{http.MethodPut, assignPath, assignForm(f.alice.ID, nodeID)}, f.h.AdminCookie())
		}
		used := callNode(t, f.h, f.calls, f.cookie, "lnd-1")

		assert.Empty(t, f.bakery.deleted())
		require.Len(t, f.bakery.baked(), 1)
		assertUsesBaked(t, used, f.bakery.baked()[0], lnd1Address)
	})

	t.Run("an account that never baked reaches no node", func(t *testing.T) {
		f := newRevocationFixture(t, bakeryBehaviour{})
		carol := f.h.CreateAccount("carol", userPassword, accountdomain.RoleUser, "lnd-2")
		opened := len(openedConnections(f.h))

		for _, nodeID := range []string{"", "lnd-3"} {
			rr := send(f.h, http.MethodPut, assignPath, assignForm(carol.ID, nodeID), withCookies(f.h.AdminCookie()))
			assertAccepted(t, rr, "assignment of "+nodeID)
		}

		assert.Empty(t, f.bakery.deleted())
		assert.Len(t, openedConnections(f.h), opened)
	})
}

// users-admin case 42: the admin drives every node with admin.macaroon, and nothing is baked.
func TestMacaroon_AdminKeepsTheAdminMacaroon(t *testing.T) {
	routes := append(drivenRoutes(t, "lnd-1"),
		drivenRoute{appRoute{http.MethodGet, nodeInfoPath + "?id=lnd-0", nil}, []string{"GetInfo"}},
		drivenRoute{appRoute{http.MethodGet, setupNodePath, nil}, []string{"WalletBalance", "GetInfo"}},
	)
	for _, r := range routes {
		t.Run(r.method+" "+r.path, func(t *testing.T) {
			h := testsupport.NewTestHarness()
			knownNodes(h, "lnd-0", "lnd-1")
			calls := usableNodes(h)
			bakery := newBakery(h)

			rr := doPlain(h, r.method, r.path, r.form)

			assert.Less(t, rr.Code, http.StatusBadRequest, rr.Body.String())
			assert.Subset(t, calls.methods(), r.rpcs)
			for _, call := range calls.all() {
				assert.Equal(t, adminMacaroon, credentialOf(call.connection), "%s: %+v", call.method, call.connection)
			}
			assert.Empty(t, bakery.baked(), "nothing is baked for the admin")
			assert.Empty(t, connectionsWith(h, userMacaroon))
		})
	}
}

// walletFlows are the two ways a user gets their own node going, neither needing a macaroon.
var walletFlows = map[string]struct {
	state lnrpc.WalletState
	route appRoute
	mocks func(h *testsupport.TestHarness)
}{
	"create": {
		state: lnrpc.WalletState_NON_EXISTING,
		route: appRoute{http.MethodPost, walletCreatePath, url.Values{"id": {"lnd-1"}, "password": {pwd}, "confirm": {pwd}}},
		mocks: func(h *testsupport.TestHarness) {
			h.GrpcFactory.WalletUnlocker.On("GenSeed", mock.Anything, mock.Anything).
				Return(&lnrpc.GenSeedResponse{CipherSeedMnemonic: seedWords()}, nil).Once()
			h.GrpcFactory.WalletUnlocker.On("InitWallet", mock.Anything, mock.Anything).Return(&lnrpc.InitWalletResponse{}, nil).Once()
		},
	},
	"unlock": {
		state: lnrpc.WalletState_LOCKED,
		route: appRoute{http.MethodPost, unlockPath, url.Values{"id": {"lnd-1"}, "password": {pwd}}},
		mocks: func(h *testsupport.TestHarness) {
			h.GrpcFactory.WalletUnlocker.On("UnlockWallet", mock.Anything, mock.Anything).Return(&lnrpc.UnlockWalletResponse{}, nil).Once()
		},
	},
}

// users-admin case 44: creating and unlocking a wallet needs no macaroon, so none is baked.
func TestMacaroon_UserWalletNeedsNone(t *testing.T) {
	for name, flow := range walletFlows {
		t.Run(name, func(t *testing.T) {
			h := testsupport.NewTestHarness()
			stateIs(h, flow.state)
			flow.mocks(h)
			// the node stops short of being usable: the follow ends without probing it
			h.GrpcFactory.State.On("SubscribeState", mock.Anything, mock.Anything).
				Return(&testsupport.StateStream{Updates: []*lnrpc.SubscribeStateResponse{{State: lnrpc.WalletState_UNLOCKED}}}, nil).Once()
			bakery := newBakery(h)
			srv := serverAs(t, h, h.LoginAs(accountdomain.RoleUser, "lnd-1"))
			stream := openStream(t, srv, sidA, tab1)
			settle()

			resp := postForm(t, srv, flow.route.path, sidA, tab1, flow.route.form)
			require.Equal(t, http.StatusOK, resp.StatusCode)
			assert.NotContains(t, mustReadBody(t, resp), "❌")
			awaitToast(t, stream)

			h.GrpcFactory.WalletUnlocker.AssertExpectations(t)
			assert.Empty(t, bakery.baked())
			require.NotEmpty(t, openedConnections(h))
			for _, c := range openedConnections(h) {
				assert.Equal(t, noMacaroon, credentialOf(c), "%+v", c)
				assert.Equal(t, lnd1Address, c.Address)
			}
		})
	}
}

// users-admin 1c: the follow outlives the request but stays the user's. Right after the wallet
// call, baking fails (no admin macaroon yet): the follow retries and never uses another one.
func TestMacaroon_FollowKeepsTheUserMacaroon(t *testing.T) {
	for name, flow := range walletFlows {
		t.Run(name, func(t *testing.T) {
			h := testsupport.NewTestHarness()
			stateIs(h, flow.state)
			flow.mocks(h)
			h.GrpcFactory.State.On("SubscribeState", mock.Anything, mock.Anything).
				Return(&testsupport.StateStream{Updates: []*lnrpc.SubscribeStateResponse{{State: lnrpc.WalletState_SERVER_ACTIVE}}}, nil).Once()
			calls := usableNodes(h)
			bakery := newBakeryWith(h, bakeryBehaviour{failedBakes: 1})
			srv := serverAs(t, h, h.LoginAs(accountdomain.RoleUser, "lnd-1"))
			stream := openStream(t, srv, sidA, tab1)
			settle()
			require.Empty(t, openedConnections(h), "the event stream reaches no node")

			resp := postForm(t, srv, flow.route.path, sidA, tab1, flow.route.form)
			require.Equal(t, http.StatusOK, resp.StatusCode)
			resp.Body.Close()
			toast := awaitToast(t, stream)

			require.Equal(t, "message", toast.Name, toast.Data)
			assertNotification(t, parseHTML(t, toast.Data), "success")
			bakes := bakery.baked()
			require.Len(t, bakes, 2, "the failed bake is tried again")
			require.NotEmpty(t, calls.all(), "the follow probes the node")
			for _, call := range calls.all() {
				assertUsesBaked(t, call.connection, bakes[1], lnd1Address)
			}
			assert.Len(t, connectionsWith(h, adminMacaroon), len(bakes), "admin.macaroon only serves to bake")
			assert.Empty(t, connectionsWith(h, otherMacaroon))
		})
	}
}

// users-admin 1c: public requests run for nobody, so they would use admin.macaroon: they must not
// reach a node, even sent by a signed-in user.
func TestMacaroon_PublicRoutesReachNoNode(t *testing.T) {
	h := testsupport.NewTestHarness()
	cookie := h.LoginAs(accountdomain.RoleUser, "lnd-1")

	for _, r := range []appRoute{
		{http.MethodGet, loginPath + "?id=lnd-0", nil},
		{http.MethodPost, loginPath, loginForm("nobody", userPassword)},
		{http.MethodGet, setupPath + "?id=lnd-0", nil},
		{http.MethodPost, setupPath, url.Values{"id": {"lnd-0"}}},
		{http.MethodGet, "/asset/missing.css", nil},
	} {
		for _, options := range clientKinds {
			send(h, r.method, r.path, r.form, append(options, withCookies(cookie))...)
		}
	}

	assert.Empty(t, openedConnections(h))
}
