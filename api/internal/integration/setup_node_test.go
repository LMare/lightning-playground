package integration

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	config "github.com/Lmare/lightning-playground"
	lnrpc "github.com/Lmare/lightning-playground/api/gRPC/github.com/lightningnetwork/lnd/lnrpc"
	"github.com/Lmare/lightning-playground/api/internal/testsupport"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"golang.org/x/net/html"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// users-admin slice 1b: /setup/node, the step following the first-run setup, about the node of
// BOOTSTRAP_NODE.

const (
	setupWalletPath  = "/api/v1/setup/node/wallet"
	bootstrapAddress = "lnd-0.lnd.test:10009"
)

// walletActions are the routes a wallet form of the setup node page may post to.
var walletActions = []string{setupWalletPath, walletCreatePath, unlockPath}

// bootstrapWords is the configured recovery seed; no word can show up in a response by chance.
// As in a real seed, the words are made of letters only.
func bootstrapWords() []string {
	words := make([]string, 24)
	for i := range words {
		words[i] = "bootword" + string(rune('a'+i))
	}
	return words
}

func withBootstrapSeed(seed string) testsupport.HarnessOption {
	return testsupport.WithConfig(func(c *config.Config) { c.BootstrapWalletSeed = seed })
}

// configuredSeed sets the seed the way a hand written env file or a mounted secret may: uneven
// spacing and a trailing line break.
func configuredSeed() testsupport.HarnessOption {
	words := bootstrapWords()
	return withBootstrapSeed(strings.Join(words[:12], " ") + "  " + strings.Join(words[12:], " ") + "\n")
}

// setupNodeHarness has a bootstrap node whose wallet is in the given state.
func setupNodeHarness(state lnrpc.WalletState, options ...testsupport.HarnessOption) *testsupport.TestHarness {
	h := testsupport.NewTestHarness(options...)
	knownNodes(h, "lnd-0", "lnd-1", "lnd-2")
	stateIs(h, state)
	return h
}

// nodeAnswers makes the usable node report its height and its confirmed on-chain balance.
func nodeAnswers(h *testsupport.TestHarness, height uint32, confirmed int64) {
	h.GrpcFactory.Lightning.On("GetInfo", mock.Anything, mock.Anything).
		Return(&lnrpc.GetInfoResponse{BlockHeight: height, SyncedToChain: true}, nil).Maybe()
	h.GrpcFactory.Lightning.On("WalletBalance", mock.Anything, mock.Anything).
		Return(&lnrpc.WalletBalanceResponse{ConfirmedBalance: confirmed, TotalBalance: confirmed}, nil).Maybe()
	h.GrpcFactory.Lightning.On("ChannelBalance", mock.Anything, mock.Anything).
		Return(&lnrpc.ChannelBalanceResponse{}, nil).Maybe()
}

// setupNodeViews returns the page as a full document and as the htmx fragment.
func setupNodeViews(t *testing.T, h *testsupport.TestHarness) map[string]*html.Node {
	t.Helper()
	views := map[string]*html.Node{}
	for kind, options := range clientKinds {
		rr := send(h, http.MethodGet, setupNodePath, nil, append(options, withCookies(h.AdminCookie()))...)
		require.Equal(t, http.StatusOK, rr.Code, "%s: %s", kind, rr.Body.String())
		assert.Contains(t, rr.Header().Get("Content-Type"), "text/html", kind)
		assert.Contains(t, rr.Header().Values("Vary"), "HX-Request", kind)
		if kind == "htmx" {
			views[kind] = parseHTML(t, rr.Body.String())
		} else {
			views[kind] = parseDocument(t, rr.Body.String())
		}
	}
	return views
}

// fullSetupNodePage returns the whole document of the page.
func fullSetupNodePage(t *testing.T, h *testsupport.TestHarness) *html.Node {
	t.Helper()
	return setupNodeViews(t, h)["plain"]
}

func formsTo(root *html.Node, path string) []*html.Node {
	return elementsWhere(root, func(n *html.Node) bool { return n.Data == "form" && valueOf(n, "hx-post") == path })
}

// onlyWalletForm returns the single form posting to action, and checks that the page offers no
// other wallet action.
func onlyWalletForm(t *testing.T, root *html.Node, action string) *html.Node {
	t.Helper()
	for _, path := range walletActions {
		if path != action {
			assert.Empty(t, formsTo(root, path), "no form posting to %s in this state", path)
		}
	}
	forms := formsTo(root, action)
	require.Len(t, forms, 1, "the form posting to %s", action)
	return forms[0]
}

func assertNoWalletForm(t *testing.T, root *html.Node) {
	t.Helper()
	for _, path := range walletActions {
		assert.Empty(t, formsTo(root, path), "no form posting to %s in this state", path)
	}
}

// submitForm posts the form as htmx does: its hidden fields plus what the user types.
func submitForm(h *testsupport.TestHarness, form *html.Node, typed url.Values) *httptest.ResponseRecorder {
	posted := url.Values{}
	for _, input := range elementsWhere(form, withTag("input")) {
		if valueOf(input, "type") == "hidden" {
			posted.Set(valueOf(input, "name"), valueOf(input, "value"))
		}
	}
	for name, values := range typed {
		posted[name] = values
	}
	return send(h, http.MethodPost, valueOf(form, "hx-post"), posted, withCookies(h.AdminCookie()), asHTMX())
}

// nodeStateRefreshers are the elements reloading something when a node changes state.
func nodeStateRefreshers(root *html.Node) []*html.Node {
	return elementsWhere(root, func(n *html.Node) bool {
		return strings.Contains(valueOf(n, "hx-trigger"), "node-state-changed from:body")
	})
}

// assertRefreshesOnNodeState checks that the page reloads on a node state change, and returns what
// it then receives.
func assertRefreshesOnNodeState(t *testing.T, h *testsupport.TestHarness, root *html.Node) []*html.Node {
	t.Helper()
	refreshers := nodeStateRefreshers(root)
	require.NotEmpty(t, refreshers, "the page follows the node state (node-state-changed from:body)")
	var received []*html.Node
	for _, element := range refreshers {
		link := valueOf(element, "hx-get")
		require.NotEmpty(t, link, "a refresh needs an hx-get")
		rr := send(h, http.MethodGet, link, nil, withCookies(h.AdminCookie()), asHTMX())
		require.Equal(t, http.StatusOK, rr.Code, link)
		received = append(received, parseHTML(t, rr.Body.String()))
	}
	return received
}

// assertRefreshShows checks that a refresh brings back the form of the current state.
func assertRefreshShows(t *testing.T, h *testsupport.TestHarness, root *html.Node, action string) {
	t.Helper()
	shown := 0
	for _, fragment := range assertRefreshesOnNodeState(t, h, root) {
		shown += len(formsTo(fragment, action))
	}
	assert.NotZero(t, shown, "the refresh renders the state of the node (form to %s)", action)
}

// doneLinks are the links of the page, menu excluded, leading to the node page.
func doneLinks(root *html.Node) []*html.Node {
	menus := elementsWhere(root, withID("menu"))
	return elementsWhere(root, func(n *html.Node) bool {
		for _, menu := range menus {
			if isInside(n, menu) {
				return false
			}
		}
		return (n.Data == "a" && valueOf(n, "href") == "/node") || valueOf(n, "hx-get") == "/node"
	})
}

func warnings(root *html.Node, kind string) []*html.Node {
	return elementsWhere(root, withValue("data-warning", kind))
}

func assertNoSeedWord(t *testing.T, rr *httptest.ResponseRecorder, msg string) {
	t.Helper()
	for _, word := range bootstrapWords() {
		require.NotContains(t, rr.Body.String(), word, msg)
		for name, values := range rr.Header() {
			require.NotContains(t, strings.Join(values, " "), word, "%s: header %s", msg, name)
		}
	}
}

func restoreForm(password, confirm string) url.Values {
	return url.Values{"password": {password}, "confirm": {confirm}}
}

// initCall is what one InitWallet call carried, and the connection used for it.
type initCall struct {
	request *lnrpc.InitWalletRequest
	address string
	// macaroonPath is the macaroon of the connection: there is none before the wallet exists.
	macaroonPath string
}

// recordInitWallet stubs InitWallet and records each call, on the goroutine of the request.
func recordInitWallet(h *testsupport.TestHarness) *[]initCall {
	calls := &[]initCall{}
	h.GrpcFactory.WalletUnlocker.On("InitWallet", mock.Anything, mock.Anything).
		Run(func(args mock.Arguments) {
			connection := lastConnection(h)
			*calls = append(*calls, initCall{
				request:      args.Get(1).(*lnrpc.InitWalletRequest),
				address:      connection.Address,
				macaroonPath: connection.MacaroonPath,
			})
		}).
		Return(&lnrpc.InitWalletResponse{AdminMacaroon: []byte("admin")}, nil)
	return calls
}

func assertNoWalletCall(t *testing.T, h *testsupport.TestHarness) {
	t.Helper()
	h.GrpcFactory.WalletUnlocker.AssertNotCalled(t, "GenSeed", mock.Anything, mock.Anything)
	h.GrpcFactory.WalletUnlocker.AssertNotCalled(t, "InitWallet", mock.Anything, mock.Anything)
}

// users-admin case 34: a node without wallet gets a form asking for its wallet password only.
func TestSetupNode_NoWalletAsksForThePassword(t *testing.T) {
	h := setupNodeHarness(lnrpc.WalletState_NON_EXISTING, configuredSeed())

	for kind, view := range setupNodeViews(t, h) {
		form := onlyWalletForm(t, view, setupWalletPath)
		assertFields(t, form, []string{"password", "confirm"}, "password", "confirm")
		assert.Empty(t, warnings(view, "no-mining-seed"), "%s: a seed is configured", kind)
	}
	assertRefreshShows(t, h, fullSetupNodePage(t, h), setupWalletPath)

	for kind, options := range clientKinds {
		rr := send(h, http.MethodGet, setupNodePath, nil, append(options, withCookies(h.AdminCookie()))...)
		assertNoSeedWord(t, rr, "the seed is never shown, "+kind)
	}
	assertNoWalletCall(t, h)
}

// users-admin case 34: the wallet is restored from the configured seed, with a rescan.
func TestSetupNode_RestoreUsesTheConfiguredSeed(t *testing.T) {
	post := map[string]func(t *testing.T, h *testsupport.TestHarness) *httptest.ResponseRecorder{
		"htmx, through the page form": func(t *testing.T, h *testsupport.TestHarness) *httptest.ResponseRecorder {
			form := onlyWalletForm(t, fullSetupNodePage(t, h), setupWalletPath)
			return submitForm(h, form, restoreForm(pwd, pwd))
		},
		"plain": func(_ *testing.T, h *testsupport.TestHarness) *httptest.ResponseRecorder {
			return doPlain(h, http.MethodPost, setupWalletPath, restoreForm(pwd, pwd))
		},
	}
	for kind, submit := range post {
		t.Run(kind, func(t *testing.T) {
			h := setupNodeHarness(lnrpc.WalletState_NON_EXISTING, configuredSeed())
			calls := recordInitWallet(h)
			mockFollowSucceedsImmediately(h)

			rr := submit(t, h)

			assertAccepted(t, rr, "restore")
			assertNoSeedWord(t, rr, "restore response")
			require.Len(t, *calls, 1, "InitWallet is called once")
			call := (*calls)[0]
			assert.Equal(t, pwd, string(call.request.GetWalletPassword()))
			assert.Equal(t, bootstrapWords(), call.request.GetCipherSeedMnemonic())
			assert.Positive(t, call.request.GetRecoveryWindow(), "LND rescans for the past coinbases")
			assert.False(t, call.request.GetStatelessInit(), "LND writes the macaroons to disk")
			assert.Equal(t, bootstrapAddress, call.address)
			assert.Empty(t, call.macaroonPath, "there is no macaroon before the wallet exists")
			h.GrpcFactory.WalletUnlocker.AssertNotCalled(t, "GenSeed", mock.Anything, mock.Anything)
		})
	}
}

// users-admin case 34: invalid input never reaches InitWallet.
func TestSetupNode_RestoreValidation(t *testing.T) {
	cases := map[string]struct {
		target string
		form   url.Values
	}{
		"missing password":     {setupWalletPath, url.Values{"confirm": {pwd}}},
		"7-byte password":      {setupWalletPath, restoreForm("short12", "short12")},
		"missing confirmation": {setupWalletPath, url.Values{"password": {pwd}}},
		"confirm mismatch":     {setupWalletPath, restoreForm(pwd, pwd+"x")},
		"query-only password":  {setupWalletPath + "?" + restoreForm(pwd, pwd).Encode(), url.Values{}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			h := setupNodeHarness(lnrpc.WalletState_NON_EXISTING, configuredSeed())

			assertRejected(t, h, appRoute{http.MethodPost, c.target, c.form}, h.AdminCookie())

			assertNoWalletCall(t, h)
		})
	}
}

// users-admin 1b: only a node without wallet can be restored.
func TestSetupNode_RestoreNeedsAMissingWallet(t *testing.T) {
	for name, state := range map[string]lnrpc.WalletState{
		"locked":        lnrpc.WalletState_LOCKED,
		"server_active": lnrpc.WalletState_SERVER_ACTIVE,
	} {
		t.Run(name, func(t *testing.T) {
			h := setupNodeHarness(state, configuredSeed())

			assertRejected(t, h, appRoute{http.MethodPost, setupWalletPath, restoreForm(pwd, pwd)}, h.AdminCookie())

			assertNoWalletCall(t, h)
		})
	}
	t.Run("unreachable", func(t *testing.T) {
		h := testsupport.NewTestHarness(configuredSeed())
		knownNodes(h, "lnd-0")
		h.GrpcFactory.State.On("GetState", mock.Anything, mock.Anything).Return(nil, errors.New("connection refused"))

		assertToast(t, doHTMX(h, http.MethodPost, setupWalletPath, restoreForm(pwd, pwd)), "error")
		assert.Equal(t, http.StatusInternalServerError, doPlain(h, http.MethodPost, setupWalletPath, restoreForm(pwd, pwd)).Code)
		assertNoWalletCall(t, h)
	})
}

// users-admin 1b: InitWallet errors are mapped as for a created wallet.
func TestSetupNode_RestoreInitWalletErrorMapping(t *testing.T) {
	for name, c := range map[string]struct {
		lndErr error
		status int
	}{
		"already exists": {status.Error(codes.Unknown, "wallet already exists"), http.StatusBadRequest},
		"other error":    {status.Error(codes.Unavailable, "connection refused"), http.StatusInternalServerError},
	} {
		t.Run(name, func(t *testing.T) {
			h := setupNodeHarness(lnrpc.WalletState_NON_EXISTING, configuredSeed())
			h.GrpcFactory.WalletUnlocker.On("InitWallet", mock.Anything, mock.Anything).Return(nil, c.lndErr)

			rr := doPlain(h, http.MethodPost, setupWalletPath, restoreForm(pwd, pwd))

			assert.Equal(t, c.status, rr.Code)
			assertToast(t, doHTMX(h, http.MethodPost, setupWalletPath, restoreForm(pwd, pwd)), "error")
		})
	}
}

// users-admin 1b: a restore is followed like a creation, so that the page refreshes.
func TestSetupNode_RestoreFollowsTheNode(t *testing.T) {
	h := setupNodeHarness(lnrpc.WalletState_NON_EXISTING, configuredSeed())
	recordInitWallet(h)
	mockFollowSucceedsImmediately(h)
	srv := newSSEServer(t, h)
	origin := openStream(t, srv, sidA, tab1)
	other := openStream(t, srv, sidB, tab1)
	settle()

	resp := postForm(t, srv, setupWalletPath, sidA, tab1, restoreForm(pwd, pwd))
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)

	origin.expect(t, "node-state", "lnd-0")
	other.expect(t, "node-state", "lnd-0")
	ready := origin.nextNotification(t, "message", "success")
	assert.Contains(t, textOf(ready), "lnd-0")
	assertSilent(t, other)
}

// users-admin 1b: without a usable seed nothing is restored, and a configured but broken seed
// never falls back to a random one, which would lose the mining rewards.
func TestSetupNode_UnusableSeedNeverInitialisesAWallet(t *testing.T) {
	words := bootstrapWords()
	for name, seed := range map[string]string{
		"none":     "",
		"one word": words[0],
		"23 words": strings.Join(words[:23], " "),
		"25 words": strings.Join(append(bootstrapWords(), "bootwordy"), " "),
	} {
		t.Run(name, func(t *testing.T) {
			h := setupNodeHarness(lnrpc.WalletState_NON_EXISTING, withBootstrapSeed(seed))

			rr := doPlain(h, http.MethodPost, setupWalletPath, restoreForm(pwd, pwd))

			assert.GreaterOrEqual(t, rr.Code, http.StatusBadRequest)
			assertNoSeedWord(t, rr, "refusal")
			htmx := doHTMX(h, http.MethodPost, setupWalletPath, restoreForm(pwd, pwd))
			assertNoSeedWord(t, htmx, "htmx refusal")
			assertNoWalletCall(t, h)
			if seed != "" {
				page := doPlain(h, http.MethodGet, setupNodePath, nil)
				assert.Empty(t, formsTo(parseDocument(t, page.Body.String()), walletCreatePath), "no random wallet is offered")
				assertNoSeedWord(t, page, "page")
			}
		})
	}
}

// users-admin case 35: a locked node can be unlocked from the page.
func TestSetupNode_LockedOffersTheUnlock(t *testing.T) {
	h := setupNodeHarness(lnrpc.WalletState_LOCKED, configuredSeed())

	for kind, view := range setupNodeViews(t, h) {
		form := onlyWalletForm(t, view, unlockPath)
		assertFields(t, form, []string{"id", "password"}, "password")
		assert.Equal(t, "lnd-0", valueOf(one(t, form, withValue("name", "id"), "node id field"), "value"), kind)
		for parent := form.Parent; parent != nil; parent = parent.Parent {
			if parent.Type == html.ElementNode && parent.Data == "dialog" {
				id := valueOf(parent, "id")
				require.NotEmpty(t, id, "%s: the unlock dialog needs an id", kind)
				assert.NotEmpty(t, elementsWhere(view, withValue("data-open-dialog", id)),
					"%s: something opens the unlock dialog (data-open-dialog=%q)", kind, id)
			}
		}
	}
	page := fullSetupNodePage(t, h)
	assertRefreshShows(t, h, page, unlockPath)

	var sent *lnrpc.UnlockWalletRequest
	h.GrpcFactory.WalletUnlocker.On("UnlockWallet", mock.Anything, mock.MatchedBy(func(r *lnrpc.UnlockWalletRequest) bool {
		sent = r
		return true
	})).Return(&lnrpc.UnlockWalletResponse{}, nil)
	mockFollowSucceedsImmediately(h)

	rr := submitForm(h, onlyWalletForm(t, page, unlockPath), url.Values{"password": {pwd}})

	assertAccepted(t, rr, "unlock")
	require.NotNil(t, sent)
	assert.Equal(t, pwd, string(sent.GetWalletPassword()))
}

// users-admin case 35: a usable node shows its balance and the link ending the setup.
func TestSetupNode_ReadyShowsTheBalanceAndTheDoneLink(t *testing.T) {
	h := setupNodeHarness(lnrpc.WalletState_SERVER_ACTIVE, configuredSeed())
	nodeAnswers(h, 1500, 5_000_000_000)

	for kind, view := range setupNodeViews(t, h) {
		assertNoWalletForm(t, view)
		assert.NotEmpty(t, doneLinks(view), "%s: a link to /node", kind)
		assert.NotEmpty(t, elementsWhere(view, withValue("data-onchain-confirmed", "5000000000")), "%s: the on-chain balance", kind)
		assert.Empty(t, warnings(view, "no-mining-rewards"), kind)
	}
}

// users-admin 1b (risk R3): an empty wallet once coinbases are mature means the rewards go
// elsewhere.
func TestSetupNode_EmptyBalanceWarnsPast100Blocks(t *testing.T) {
	for name, c := range map[string]struct {
		height    uint32
		confirmed int64
		warned    bool
	}{
		"empty, new chain":     {0, 0, false},
		"empty at 100 blocks":  {100, 0, false},
		"empty at 101 blocks":  {101, 0, true},
		"funded at 101 blocks": {101, 1, false},
	} {
		t.Run(name, func(t *testing.T) {
			h := setupNodeHarness(lnrpc.WalletState_SERVER_ACTIVE, configuredSeed())
			nodeAnswers(h, c.height, c.confirmed)

			for kind, view := range setupNodeViews(t, h) {
				assert.Equal(t, c.warned, len(warnings(view, "no-mining-rewards")) > 0, "%s: warning shown", kind)
				assert.NotEmpty(t, doneLinks(view), "%s: the setup can always end", kind)
			}
		})
	}
}

// users-admin 1b: an unknown balance is not an empty one.
func TestSetupNode_UnreadableBalanceDoesNotWarn(t *testing.T) {
	h := setupNodeHarness(lnrpc.WalletState_SERVER_ACTIVE, configuredSeed())
	h.GrpcFactory.Lightning.On("GetInfo", mock.Anything, mock.Anything).Return(&lnrpc.GetInfoResponse{BlockHeight: 1500}, nil)
	h.GrpcFactory.Lightning.On("WalletBalance", mock.Anything, mock.Anything).Return(nil, errors.New("rpc down")).Maybe()
	h.GrpcFactory.Lightning.On("ChannelBalance", mock.Anything, mock.Anything).Return(nil, errors.New("rpc down")).Maybe()

	for kind, view := range setupNodeViews(t, h) {
		assert.Empty(t, warnings(view, "no-mining-rewards"), kind)
		assert.Empty(t, elementsWhere(view, withValue("data-onchain-confirmed", "0")), "%s: no made up balance", kind)
		assert.NotEmpty(t, doneLinks(view), kind)
	}
}

// users-admin 1b: while the node cannot be used, no wallet action is offered and the page follows
// the node.
func TestSetupNode_NotUsableYetOffersNoAction(t *testing.T) {
	for name, state := range map[string]func(h *testsupport.TestHarness){
		"starting": func(h *testsupport.TestHarness) { stateIs(h, lnrpc.WalletState_UNLOCKED) },
		"unreachable": func(h *testsupport.TestHarness) {
			h.GrpcFactory.State.On("GetState", mock.Anything, mock.Anything).Return(nil, errors.New("connection refused"))
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := testsupport.NewTestHarness(configuredSeed())
			knownNodes(h, "lnd-0")
			state(h)

			for _, view := range setupNodeViews(t, h) {
				assertNoWalletForm(t, view)
			}
			assertRefreshesOnNodeState(t, h, fullSetupNodePage(t, h))
		})
	}
}

// users-admin 1b: the page and its action are about BOOTSTRAP_NODE, whatever the request says.
func TestSetupNode_ServesOnlyTheBootstrapNode(t *testing.T) {
	const address = "lnd-2.lnd.test:10009"
	h := setupNodeHarness(lnrpc.WalletState_NON_EXISTING, configuredSeed(),
		testsupport.WithConfig(func(c *config.Config) { c.BootstrapNode = "lnd-2" }))

	page := doPlain(h, http.MethodGet, setupNodePath+"?id=lnd-1", nil)

	require.Equal(t, http.StatusOK, page.Code)
	assert.Contains(t, page.Body.String(), "lnd-2")
	require.NotEmpty(t, openedConnections(h), "the state of the node is read")
	for _, connection := range openedConnections(h) {
		assert.Equal(t, address, connection.Address)
	}

	calls := recordInitWallet(h)
	mockFollowSucceedsImmediately(h)
	form := restoreForm(pwd, pwd)
	form.Set("id", "lnd-1")

	rr := doPlain(h, http.MethodPost, setupWalletPath+"?id=lnd-1", form)

	assertAccepted(t, rr, "restore")
	require.Len(t, *calls, 1)
	assert.Equal(t, address, (*calls)[0].address)
}

// users-admin case 36: without a configured seed the page uses the normal creation flow.
func TestSetupNode_WithoutASeedUsesTheCreateFlow(t *testing.T) {
	h := setupNodeHarness(lnrpc.WalletState_NON_EXISTING)

	for kind, view := range setupNodeViews(t, h) {
		form := onlyWalletForm(t, view, walletCreatePath)
		assertFields(t, form, []string{"id", "password", "confirm"}, "password", "confirm")
		assert.Equal(t, "lnd-0", valueOf(one(t, form, withValue("name", "id"), "node id field"), "value"), kind)
		assert.Equal(t, "#wallet-seed", valueOf(form, "hx-target"), "%s: the seed is shown once", kind)
		one(t, view, withID("wallet-seed"), "#wallet-seed, "+kind)
		assert.NotEmpty(t, warnings(view, "no-mining-seed"), "%s: the rewards will not reach this node", kind)
	}

	page := fullSetupNodePage(t, h)
	assertRefreshShows(t, h, page, walletCreatePath)
	// a refresh, which the creation itself triggers, must not wipe the seed shown once
	seedHolder := one(t, page, withID("wallet-seed"), "#wallet-seed")
	for _, element := range nodeStateRefreshers(page) {
		target := swapTarget(t, page, element)
		assert.False(t, seedHolder == target || isInside(seedHolder, target), "#wallet-seed is outside of what is refreshed")
	}

	words := seedWords()
	mockWalletCreation(h, words)

	rr := submitForm(h, onlyWalletForm(t, page, walletCreatePath), restoreForm(pwd, pwd))

	require.Equal(t, http.StatusOK, rr.Code)
	list := one(t, parseHTML(t, rr.Body.String()), withID("wallet-seed-words"), "#wallet-seed-words")
	assert.Len(t, elementsWhere(list, withTag("li")), len(words))
	h.GrpcFactory.WalletUnlocker.AssertCalled(t, "GenSeed", mock.Anything, mock.Anything)
	h.GrpcFactory.WalletUnlocker.AssertCalled(t, "InitWallet", mock.Anything, mock.MatchedBy(func(r *lnrpc.InitWalletRequest) bool {
		return assert.ObjectsAreEqual(words, r.GetCipherSeedMnemonic()) && string(r.GetWalletPassword()) == pwd
	}))
}

// swapTarget is the element replaced by the request of element: its hx-target, itself by default.
func swapTarget(t *testing.T, root, element *html.Node) *html.Node {
	t.Helper()
	target := valueOf(element, "hx-target")
	if target == "" || target == "this" {
		return element
	}
	require.True(t, strings.HasPrefix(target, "#"), "a refresh targets itself or an id, got %q", target)
	return one(t, root, withID(strings.TrimPrefix(target, "#")), "refresh target "+target)
}

// users-admin 1b: neither the configured seed nor the wallet password is logged or sent back.
func TestSetupNode_SecretsNeverLeak(t *testing.T) {
	scenarios := map[string]func(h *testsupport.TestHarness){
		"restored": func(h *testsupport.TestHarness) {
			stateIs(h, lnrpc.WalletState_NON_EXISTING)
			recordInitWallet(h)
			mockFollowSucceedsImmediately(h)
		},
		"already exists": func(h *testsupport.TestHarness) {
			stateIs(h, lnrpc.WalletState_NON_EXISTING)
			h.GrpcFactory.WalletUnlocker.On("InitWallet", mock.Anything, mock.Anything).
				Return(nil, status.Error(codes.Unknown, "wallet already exists"))
		},
		"lnd error": func(h *testsupport.TestHarness) {
			stateIs(h, lnrpc.WalletState_NON_EXISTING)
			h.GrpcFactory.WalletUnlocker.On("InitWallet", mock.Anything, mock.Anything).Return(nil, errors.New("boom"))
		},
		"locked": func(h *testsupport.TestHarness) {
			stateIs(h, lnrpc.WalletState_LOCKED)
		},
		"unreachable": func(h *testsupport.TestHarness) {
			h.GrpcFactory.State.On("GetState", mock.Anything, mock.Anything).Return(nil, errors.New("down"))
		},
	}
	for name, setup := range scenarios {
		t.Run(name, func(t *testing.T) {
			h := testsupport.NewTestHarness(configuredSeed())
			knownNodes(h, "lnd-0")
			setup(h)
			var responses []*httptest.ResponseRecorder

			output := captureOutput(t, func() {
				responses = []*httptest.ResponseRecorder{
					doPlain(h, http.MethodGet, setupNodePath, nil),
					doHTMX(h, http.MethodGet, setupNodePath, nil),
					doHTMX(h, http.MethodPost, setupWalletPath, restoreForm(pwd, pwd)),
					doPlain(h, http.MethodPost, setupWalletPath, restoreForm(pwd, pwd)),
					doHTMX(h, http.MethodPost, setupWalletPath, restoreForm(pwd, pwd+"x")),
				}
			})

			assert.NotContains(t, output, pwd, "the password is logged")
			for _, word := range bootstrapWords() {
				assert.NotContains(t, output, word, "the seed is logged")
			}
			for i, rr := range responses {
				assertNoSeedWord(t, rr, fmt.Sprintf("response %d", i))
				assert.NotContains(t, rr.Body.String(), pwd, "response %d", i)
			}
		})
	}
}
