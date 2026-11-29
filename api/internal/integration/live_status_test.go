package integration

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	lnrpc "github.com/Lmare/lightning-playground/api/gRPC/github.com/lightningnetwork/lnd/lnrpc"
	"github.com/Lmare/lightning-playground/api/internal/infra/sse"
	"github.com/Lmare/lightning-playground/api/internal/testsupport"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"golang.org/x/net/html"
)

// postForm sends an HTMX POST over a real server, with the session cookie and tab header the
// handler uses to build the recipient of the follow's toasts.
func postForm(t *testing.T, srv *httptest.Server, path, sid, tab string, form url.Values) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, srv.URL+path, strings.NewReader(form.Encode()))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("HX-Request", "true")
	if sid != "" {
		req.AddCookie(&http.Cookie{Name: sessionCookie, Value: sid})
	}
	if tab != "" {
		req.Header.Set("X-Tab-ID", tab)
	}
	resp, err := srv.Client().Do(req)
	require.NoError(t, err)
	return resp
}

func mustReadBody(t *testing.T, resp *http.Response) string {
	t.Helper()
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return string(b)
}

// case 16: an unlock success follows the node up to server_active: every client gets one
// node-state per streamed state (the last one after a successful GetInfo probe), and only the
// initiating tab gets the "ready" toast.
func TestLiveStatus_UnlockSuccessFollowsToServerActive(t *testing.T) {
	h := testsupport.NewTestHarness()
	stateIs(h, lnrpc.WalletState_LOCKED)
	h.GrpcFactory.WalletUnlocker.On("UnlockWallet", mock.Anything, mock.Anything).Return(&lnrpc.UnlockWalletResponse{}, nil)
	h.GrpcFactory.State.On("SubscribeState", mock.Anything, mock.Anything).Return(&testsupport.StateStream{Updates: []*lnrpc.SubscribeStateResponse{
		{State: lnrpc.WalletState_UNLOCKED},
		{State: lnrpc.WalletState_RPC_ACTIVE},
		{State: lnrpc.WalletState_SERVER_ACTIVE},
	}}, nil)
	h.GrpcFactory.Lightning.On("GetInfo", mock.Anything, mock.Anything).Return(&lnrpc.GetInfoResponse{}, nil)

	srv := newSSEServer(t, h)
	origin := openStream(t, srv, sidA, tab1)
	other := openStream(t, srv, sidB, tab1)
	settle()

	resp := postForm(t, srv, unlockPath, sidA, tab1, unlockForm())
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)

	for i := 0; i < 3; i++ {
		origin.expect(t, "node-state", "lnd-0")
		other.expect(t, "node-state", "lnd-0")
	}
	ready := origin.nextNotification(t, "message", "success")
	assert.Contains(t, textOf(ready), "lnd-0")
	assertSilent(t, other)
}

// case 17: a create success triggers the same follow.
func TestLiveStatus_CreateSuccessFollowsToServerActive(t *testing.T) {
	h := testsupport.NewTestHarness()
	stateIs(h, lnrpc.WalletState_NON_EXISTING)
	h.GrpcFactory.WalletUnlocker.On("GenSeed", mock.Anything, mock.Anything).Return(&lnrpc.GenSeedResponse{CipherSeedMnemonic: seedWords()}, nil)
	h.GrpcFactory.WalletUnlocker.On("InitWallet", mock.Anything, mock.Anything).Return(&lnrpc.InitWalletResponse{}, nil)
	h.GrpcFactory.State.On("SubscribeState", mock.Anything, mock.Anything).Return(&testsupport.StateStream{Updates: []*lnrpc.SubscribeStateResponse{
		{State: lnrpc.WalletState_RPC_ACTIVE},
		{State: lnrpc.WalletState_SERVER_ACTIVE},
	}}, nil)
	h.GrpcFactory.Lightning.On("GetInfo", mock.Anything, mock.Anything).Return(&lnrpc.GetInfoResponse{}, nil)

	srv := newSSEServer(t, h)
	origin := openStream(t, srv, sidA, tab1)
	other := openStream(t, srv, sidB, tab1)
	settle()

	resp := postForm(t, srv, walletCreatePath, sidA, tab1, createForm(pwd, pwd))
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)

	for i := 0; i < 2; i++ {
		origin.expect(t, "node-state", "lnd-0")
		other.expect(t, "node-state", "lnd-0")
	}
	ready := origin.nextNotification(t, "message", "success")
	assert.Contains(t, textOf(ready), "lnd-0")
	assertSilent(t, other)
}

// case 18: the stream ends with an error before server_active: every client still gets a final
// node-state, and the initiator gets an error toast.
func TestLiveStatus_SubscribeStateErrorEndsWithNotReady(t *testing.T) {
	h := testsupport.NewTestHarness()
	stateIs(h, lnrpc.WalletState_LOCKED)
	h.GrpcFactory.WalletUnlocker.On("UnlockWallet", mock.Anything, mock.Anything).Return(&lnrpc.UnlockWalletResponse{}, nil)
	h.GrpcFactory.State.On("SubscribeState", mock.Anything, mock.Anything).Return(&testsupport.StateStream{
		Updates: []*lnrpc.SubscribeStateResponse{{State: lnrpc.WalletState_UNLOCKED}},
		RecvErr: errors.New("stream closed"),
	}, nil)

	srv := newSSEServer(t, h)
	origin := openStream(t, srv, sidA, tab1)
	other := openStream(t, srv, sidB, tab1)
	settle()

	resp := postForm(t, srv, unlockPath, sidA, tab1, unlockForm())
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)

	origin.expect(t, "node-state", "lnd-0") // UNLOCKED
	other.expect(t, "node-state", "lnd-0")
	origin.expect(t, "node-state", "lnd-0") // the final one, once the stream fails
	other.expect(t, "node-state", "lnd-0")

	failure := origin.nextNotification(t, "error", "error")
	assert.Contains(t, textOf(failure), "lnd-0")
	assertSilent(t, other)
}

// case 19: the stream cannot even be opened: the unlock still answers success, and the initiator
// gets an error toast after a single node-state.
func TestLiveStatus_SubscribeStateCannotOpen(t *testing.T) {
	h := testsupport.NewTestHarness()
	stateIs(h, lnrpc.WalletState_LOCKED)
	h.GrpcFactory.WalletUnlocker.On("UnlockWallet", mock.Anything, mock.Anything).Return(&lnrpc.UnlockWalletResponse{}, nil)
	h.GrpcFactory.State.On("SubscribeState", mock.Anything, mock.Anything).Return(nil, errors.New("cannot open stream"))

	srv := newSSEServer(t, h)
	origin := openStream(t, srv, sidA, tab1)
	settle()

	resp := postForm(t, srv, unlockPath, sidA, tab1, unlockForm())
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Contains(t, mustReadBody(t, resp), "✅", "the unlock itself still answers success")

	origin.expect(t, "node-state", "lnd-0")
	failure := origin.nextNotification(t, "error", "error")
	assert.Contains(t, textOf(failure), "lnd-0")
}

// case 20: a node-state notification is written as escaped plain data, with no notification
// markup; message/error notifications are still rendered as notifications.
func TestLiveStatus_NodeStateIsEscapedPlainData(t *testing.T) {
	h := testsupport.NewTestHarness()
	srv := newSSEServer(t, h)
	client := openStream(t, srv, sidA, tab1)
	settle()

	require.NoError(t, h.Bus.Publish(sse.Notification{
		Audience: sse.Audience{Kind: sse.AudienceAll},
		Event:    "node-state",
		Data:     "<b>lnd-0</b>",
	}))
	e := client.next(t)
	assert.Equal(t, "node-state", e.Name)
	assert.Equal(t, "&lt;b&gt;lnd-0&lt;/b&gt;", e.Data)
	assert.NotContains(t, e.Data, "data-notification")

	for _, event := range []string{"message", "error"} {
		require.NoError(t, h.Bus.Publish(sse.Notification{
			Audience: sse.Audience{Kind: sse.AudienceAll},
			Event:    event,
			Data:     "still a notification",
			Level:    sse.LevelInfo,
		}))
		n := client.nextNotification(t, event, "info")
		assert.Contains(t, textOf(n), "still a notification")
	}
}

// case 21: HTML contract of the live status plumbing.
func TestLiveStatus_HTMLContract(t *testing.T) {
	h := testsupport.NewTestHarness()

	page := doPlain(h, http.MethodGet, "/node", nil).Body.String()
	doc, err := html.Parse(strings.NewReader(page))
	require.NoError(t, err)

	stream := one(t, doc, withAttribute("sse-connect"), "sse-connect element")
	signal := one(t, doc, func(n *html.Node) bool { return valueOf(n, "sse-swap") == "node-state" }, "element listening to node-state")
	assert.True(t, isInside(signal, stream), "the node-state listener must be inside sse-connect")
	assert.Contains(t, valueOf(signal, "hx-on"), "node-state-changed")

	tbody := tagContaining(page, `id="table-nodes-body"`)
	trigger := regexp.MustCompile(`hx-trigger="([^"]*)"`).FindStringSubmatch(tbody)
	require.NotNil(t, trigger, "the node list needs an hx-trigger")
	assert.Contains(t, commaList(trigger[1]), "node-state-changed from:body")
	assert.Contains(t, commaList(trigger[1]), "wallet-created from:body")

	// the blocked panel listens to the same event name
	panel := panelWithState(t, lnrpc.WalletState_LOCKED, nil)
	unavailable := one(t, panel, withID("node-unavailable"), "#node-unavailable")
	assert.Contains(t, commaList(valueOf(unavailable, "hx-trigger")), "node-state-changed from:body")
}
