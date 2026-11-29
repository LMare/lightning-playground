package integration

import (
	"net/http"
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
)

// users-admin slice 1b: with BOOTSTRAP_WALLET_SEED configured, the wallet of the bootstrap node is
// only restored from it (/setup/node): a random wallet would lose the mining rewards. Without a
// seed the node behaves like any other, which the wallet creation, node list and panel tests cover
// on lnd-0.

// bootstrapPlacements are the configured bootstrap node and one that is not it.
var bootstrapPlacements = map[string]struct{ bootstrap, other string }{
	"default bootstrap node": {"lnd-0", "lnd-1"},
	"moved bootstrap node":   {"lnd-2", "lnd-0"},
}

func withBootstrapNode(id string) testsupport.HarnessOption {
	return testsupport.WithConfig(func(c *config.Config) { c.BootstrapNode = id })
}

func createFormFor(id string) url.Values {
	return url.Values{"id": {id}, "password": {pwd}, "confirm": {pwd}}
}

func panelFragment(t *testing.T, h *testsupport.TestHarness, id string) *html.Node {
	t.Helper()
	rr := doHTMX(h, http.MethodGet, "/node/panel?id="+id, nil)
	require.Equal(t, http.StatusOK, rr.Code)
	return parseHTML(t, rr.Body.String())
}

// setupLinks are the links under root leading to /setup/node: a plain link, or an htmx one
// replacing the page body.
func setupLinks(root *html.Node) []*html.Node {
	return elementsWhere(root, func(n *html.Node) bool {
		return (n.Data == "a" && valueOf(n, "href") == setupNodePath) ||
			(valueOf(n, "hx-get") == setupNodePath && valueOf(n, "hx-target") == "#result")
	})
}

func TestBootstrapWallet_PanelPointsToTheSetupPage(t *testing.T) {
	for name, c := range bootstrapPlacements {
		t.Run(name, func(t *testing.T) {
			h := setupNodeHarness(lnrpc.WalletState_NON_EXISTING, configuredSeed(), withBootstrapNode(c.bootstrap))

			panel := panelFragment(t, h, c.bootstrap)

			unavailable := one(t, panel, withID("node-unavailable"), "#node-unavailable")
			assert.Equal(t, "no_wallet", valueOf(unavailable, "data-availability"))
			assert.Contains(t, commaList(valueOf(unavailable, "hx-trigger")), "node-state-changed from:body",
				"the panel still follows the node")
			assert.Empty(t, elementsWhere(panel, withAttribute("data-create-wallet-id")), "no create wallet button")
			assert.Empty(t, formsTo(panel, walletCreatePath))
			assert.NotEmpty(t, setupLinks(unavailable), "the panel points to %s", setupNodePath)
			onlyWalletForm(t, fullSetupNodePage(t, h), setupWalletPath) // where the link leads
		})
	}
}

func TestBootstrapWallet_ListOffersNoCreateButtonForTheBootstrapNode(t *testing.T) {
	for name, c := range bootstrapPlacements {
		t.Run(name, func(t *testing.T) {
			h := setupNodeHarness(lnrpc.WalletState_NON_EXISTING, configuredSeed(), withBootstrapNode(c.bootstrap))

			body := doHTMX(h, http.MethodGet, "/api/v1/lightning/nodes", nil).Body.String()

			assert.Contains(t, rowHTML(body, c.bootstrap), `data-wallet-state="non_existing"`)
			assert.Empty(t, tagContaining(body, `data-create-wallet-id="`+c.bootstrap+`"`))
			assert.NotEmpty(t, tagContaining(body, `data-create-wallet-id="`+c.other+`"`), "other nodes keep their button")
		})
	}
}

// The refusal is enforced by the route, not only by hiding the buttons.
func TestBootstrapWallet_CreateIsRefused(t *testing.T) {
	requests := map[string]struct {
		target string
		form   url.Values
	}{
		"id in the body":          {walletCreatePath, createFormFor("lnd-0")},
		"id in the query string":  {walletCreatePath + "?id=lnd-0", url.Values{"password": {pwd}, "confirm": {pwd}}},
		"another id in the query": {walletCreatePath + "?id=lnd-1", createFormFor("lnd-0")},
		"bootstrap id sent twice": {walletCreatePath, url.Values{"id": {"lnd-0", "lnd-1"}, "password": {pwd}, "confirm": {pwd}}},
	}
	seeds := map[string]testsupport.HarnessOption{
		"seed":           configuredSeed(),
		"malformed seed": withBootstrapSeed(strings.Join(bootstrapWords()[:23], " ")),
	}
	for seedName, seed := range seeds {
		for name, r := range requests {
			t.Run(seedName+", "+name, func(t *testing.T) {
				h := setupNodeHarness(lnrpc.WalletState_NON_EXISTING, seed)
				mockWalletCreation(h, seedWords()) // would succeed if it were reached

				htmx := doHTMX(h, http.MethodPost, r.target, r.form)
				plain := doPlain(h, http.MethodPost, r.target, r.form)

				assertToast(t, htmx, "error")
				assert.Empty(t, htmx.Header().Get("HX-Trigger"), "no wallet was created")
				assert.Equal(t, http.StatusBadRequest, plain.Code)
				assert.NotEmpty(t, strings.TrimSpace(plain.Body.String()))
				assert.Equal(t, "no-store", htmx.Header().Get("Cache-Control"))
				assert.Equal(t, "no-store", plain.Header().Get("Cache-Control"))
				assertNoWalletCall(t, h)
			})
		}
	}
}

func TestBootstrapWallet_CreateIsRefusedForTheConfiguredNodeOnly(t *testing.T) {
	for name, c := range bootstrapPlacements {
		t.Run(name, func(t *testing.T) {
			h := setupNodeHarness(lnrpc.WalletState_NON_EXISTING, configuredSeed(), withBootstrapNode(c.bootstrap))
			words := seedWords()
			mockWalletCreation(h, words)

			refused := doPlain(h, http.MethodPost, walletCreatePath, createFormFor(c.bootstrap))

			assert.Equal(t, http.StatusBadRequest, refused.Code)
			assertNoWalletCall(t, h)

			panel := panelFragment(t, h, c.other)
			one(t, panel, withValue("data-create-wallet-id", c.other), "create wallet button of "+c.other)
			assert.Empty(t, setupLinks(panel), "other nodes are not set up on %s", setupNodePath)

			rr := doHTMX(h, http.MethodPost, walletCreatePath, createFormFor(c.other))

			require.Equal(t, http.StatusOK, rr.Code)
			assert.Equal(t, "wallet-created", rr.Header().Get("HX-Trigger"))
			one(t, parseHTML(t, rr.Body.String()), withID("wallet-seed-words"), "#wallet-seed-words")
			h.GrpcFactory.WalletUnlocker.AssertNumberOfCalls(t, "GenSeed", 1)
			h.GrpcFactory.WalletUnlocker.AssertCalled(t, "InitWallet", mock.Anything, mock.MatchedBy(func(r *lnrpc.InitWalletRequest) bool {
				return assert.ObjectsAreEqual(words, r.GetCipherSeedMnemonic())
			}))
		})
	}
}

// A seed only changes how the wallet is created: a locked bootstrap node is unlocked as before.
func TestBootstrapWallet_LockedPanelStillOffersTheUnlock(t *testing.T) {
	h := setupNodeHarness(lnrpc.WalletState_LOCKED, configuredSeed())

	panel := panelFragment(t, h, "lnd-0")

	one(t, panel, withValue("data-unlock-id", "lnd-0"), "unlock button")
}
