package integration

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	lnrpc "github.com/Lmare/lightning-playground/api/gRPC/github.com/lightningnetwork/lnd/lnrpc"
	"github.com/Lmare/lightning-playground/api/internal/testsupport"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"golang.org/x/net/html"
)

// panelWithState renders the panel of lnd-0 for a given wallet state; infoErr, when set, makes
// GetInfo fail (only meaningful for SERVER_ACTIVE, the only state where GetInfo is probed).
func panelWithState(t *testing.T, state lnrpc.WalletState, infoErr error) *html.Node {
	t.Helper()
	h := testsupport.NewTestHarness()
	h.GrpcFactory.State.On("GetState", mock.Anything, mock.Anything).Return(&lnrpc.GetStateResponse{State: state}, nil)
	if state == lnrpc.WalletState_SERVER_ACTIVE {
		if infoErr != nil {
			h.GrpcFactory.Lightning.On("GetInfo", mock.Anything, mock.Anything).Return(nil, infoErr)
		} else {
			h.GrpcFactory.Lightning.On("GetInfo", mock.Anything, mock.Anything).Return(&lnrpc.GetInfoResponse{}, nil)
		}
	}
	rr := doHTMX(h, http.MethodGet, "/node/panel?id=lnd-0", nil)
	require.Equal(t, http.StatusOK, rr.Code)
	return parseHTML(t, rr.Body.String())
}

func panelWithStateError(t *testing.T) *html.Node {
	t.Helper()
	h := testsupport.NewTestHarness()
	h.GrpcFactory.State.On("GetState", mock.Anything, mock.Anything).Return(nil, errors.New("down"))
	rr := doHTMX(h, http.MethodGet, "/node/panel?id=lnd-0", nil)
	require.Equal(t, http.StatusOK, rr.Code)
	return parseHTML(t, rr.Body.String())
}

// assertNoActionBlockedPanel checks a blocked panel that offers no call to action (starting,
// unreachable): same data-availability marker, no unlock/create-wallet button.
func assertNoActionBlockedPanel(t *testing.T, panel *html.Node, availability string) {
	t.Helper()
	unavailable := one(t, panel, withID("node-unavailable"), "#node-unavailable")
	assert.Equal(t, availability, valueOf(unavailable, "data-availability"))
	assert.Empty(t, elementsWhere(unavailable, withAttribute("data-unlock-id")))
	assert.Empty(t, elementsWhere(unavailable, withAttribute("data-create-wallet-id")))
}

// case 12
func TestPanel_Locked(t *testing.T) {
	panel := panelWithState(t, lnrpc.WalletState_LOCKED, nil)

	unavailable := one(t, panel, withID("node-unavailable"), "#node-unavailable")
	assert.Equal(t, "section", unavailable.Data)
	assert.Equal(t, "locked", valueOf(unavailable, "data-availability"))
	assertLabelledByHeading(t, panel, unavailable)

	unlock := one(t, panel, withValue("data-unlock-id", "lnd-0"), "unlock button")
	assert.True(t, isInside(unlock, unavailable), "the unlock button belongs to the blocked panel")

	trigger := commaList(valueOf(unavailable, "hx-trigger"))
	assert.Contains(t, trigger, "node-state-changed from:body")
	assert.Equal(t, "#node-panel", valueOf(unavailable, "hx-target"))

	refresh := one(t, panel, func(n *html.Node) bool {
		return n.Data == "button" && strings.Contains(valueOf(n, "hx-get"), "/node/panel")
	}, "refresh button")
	assert.Equal(t, "#node-panel", valueOf(refresh, "hx-target"))

	one(t, panel, withID("selected-node"), "#selected-node")

	for _, path := range []string{"/api/v1/lightning/peer", "/api/v1/lightning/channel", "/api/v1/lightning/invoice", "/api/v1/lightning/payment"} {
		assert.Empty(t, elementsWhere(panel, withValue("hx-post", path)), "no form posts to %s", path)
	}
	for _, section := range []string{"balance", "channels", "nodeInfo", "uri"} {
		assert.Empty(t, elementsWhere(panel, withValue("hx-get", "/api/v1/lightning/"+section+"?id=lnd-0")), "no hx-get to %s", section)
	}

	// the unlock dialog opened by this button already lives on the node page
	page := doPlain(testsupport.NewTestHarness(), http.MethodGet, "/node", nil).Body.String()
	assert.Contains(t, page, `id="unlock-dialog"`)
}

// case 13
func TestPanel_NoWallet(t *testing.T) {
	panel := panelWithState(t, lnrpc.WalletState_NON_EXISTING, nil)

	unavailable := one(t, panel, withID("node-unavailable"), "#node-unavailable")
	assert.Equal(t, "no_wallet", valueOf(unavailable, "data-availability"))

	create := one(t, panel, withValue("data-create-wallet-id", "lnd-0"), "create-wallet button")
	assert.True(t, isInside(create, unavailable))
}

// case 14: starting covers unlocked, rpc_active, waiting_to_start, and server_active with a
// failing GetInfo (the macaroon has not reached the api yet).
func TestPanel_Starting(t *testing.T) {
	for _, s := range []lnrpc.WalletState{lnrpc.WalletState_UNLOCKED, lnrpc.WalletState_RPC_ACTIVE, lnrpc.WalletState_WAITING_TO_START} {
		t.Run(s.String(), func(t *testing.T) {
			assertNoActionBlockedPanel(t, panelWithState(t, s, nil), "starting")
		})
	}
	t.Run("server_active, GetInfo error", func(t *testing.T) {
		assertNoActionBlockedPanel(t, panelWithState(t, lnrpc.WalletState_SERVER_ACTIVE, errors.New("rpc down")), "starting")
	})
}

// case 14: unreachable covers a GetState error and an unknown wallet state.
func TestPanel_Unreachable(t *testing.T) {
	t.Run("GetState error", func(t *testing.T) {
		assertNoActionBlockedPanel(t, panelWithStateError(t), "unreachable")
	})
	t.Run("unknown state", func(t *testing.T) {
		assertNoActionBlockedPanel(t, panelWithState(t, lnrpc.WalletState(999), nil), "unreachable")
	})
}
