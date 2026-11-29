package integration

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	lnrpc "github.com/Lmare/lightning-playground/api/gRPC/github.com/lightningnetwork/lnd/lnrpc"
	"github.com/Lmare/lightning-playground/api/internal/testsupport"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// parseHTML parses a fragment as the content of a <body>, which is returned.
func parseHTML(t *testing.T, fragment string) *html.Node {
	t.Helper()
	body := &html.Node{Type: html.ElementNode, Data: "body", DataAtom: atom.Body}
	nodes, err := html.ParseFragment(strings.NewReader(fragment), body)
	require.NoError(t, err)
	for _, n := range nodes {
		body.AppendChild(n)
	}
	return body
}

// textOf is the text content of the element.
func textOf(n *html.Node) string {
	if n.Type == html.TextNode {
		return n.Data
	}
	var b strings.Builder
	for child := n.FirstChild; child != nil; child = child.NextSibling {
		b.WriteString(textOf(child))
	}
	return b.String()
}

func withTag(tag string) func(*html.Node) bool {
	return func(n *html.Node) bool { return n.Data == tag }
}

func withValue(name, value string) func(*html.Node) bool {
	return func(n *html.Node) bool {
		got, ok := attribute(n, name)
		return ok && got == value
	}
}

func valueOf(n *html.Node, name string) string {
	v, _ := attribute(n, name)
	return v
}

// levelMarkers is the marker shown by a notification of each level (the information sign is
// matched without its optional emoji variation selector).
var levelMarkers = map[string]string{"info": "ℹ", "success": "✅", "error": "❌"}

// assertNotification checks that scope holds one notification of the level, with its marker, its
// close button and the alert role for errors only. It returns the notification.
func assertNotification(t *testing.T, scope *html.Node, level string) *html.Node {
	t.Helper()
	found := elementsWhere(scope, withAttribute("data-notification"))
	require.Len(t, found, 1, "one message makes one [data-notification]")
	n := found[0]

	assert.Equal(t, level, valueOf(n, "data-level"))
	for other, marker := range levelMarkers {
		if other == level {
			assert.Contains(t, textOf(n), marker, "marker of level %s", level)
		} else {
			assert.NotContains(t, textOf(n), marker, "a %s notification has no %s marker", level, other)
		}
	}

	if level == "error" {
		assert.Equal(t, "alert", valueOf(n, "role"), "an error is an alert")
	} else {
		assert.NotEqual(t, "alert", valueOf(n, "role"), "only errors are alerts")
	}

	closers := elementsWhere(n, withAttribute("data-notification-close"))
	require.Len(t, closers, 1, "the notification can be closed")
	assert.Equal(t, "button", closers[0].Data)
	assert.Equal(t, "button", valueOf(closers[0], "type"))
	assert.NotEmpty(t, strings.TrimSpace(valueOf(closers[0], "aria-label")), "the close button has an accessible name")

	return n
}

// assertToast checks an HTMX response that appends one notification of the level to the stack.
func assertToast(t *testing.T, rr *httptest.ResponseRecorder, level string) *html.Node {
	t.Helper()
	require.Equal(t, http.StatusOK, rr.Code)
	assert.Contains(t, rr.Header().Get("Content-Type"), "text/html")
	wrappers := elementsWhere(parseHTML(t, rr.Body.String()), withValue("hx-swap-oob", "beforeend:#notifications"))
	require.Len(t, wrappers, 1, "the notification is appended out-of-band to #notifications: %s", rr.Body.String())
	// htmx inserts the children of a beforeend out-of-band element, not the element itself
	_, onWrapper := attribute(wrappers[0], "data-notification")
	require.False(t, onWrapper, "the notification must be inside the out-of-band wrapper")
	return assertNotification(t, wrappers[0], level)
}

// refonte-ihm case 1
func TestNotification_HTMXSuccessIsAppendedToTheStack(t *testing.T) {
	h := testsupport.NewTestHarness()
	h.GrpcFactory.Lightning.On("ConnectPeer", mock.Anything, mock.Anything).Return(&lnrpc.ConnectPeerResponse{}, nil)

	rr := doHTMX(h, http.MethodPost, "/api/v1/lightning/peer", url.Values{"id": {"lnd-0"}, "uri": {"02ab@h:9735"}})

	n := assertToast(t, rr, "success")
	assert.Contains(t, textOf(n), "Peer successfully added.")
	// ui-polish (I12), case 9: a code is only for the async payment notifications, not for a
	// synchronous HTMX toast.
	assert.Empty(t, valueOf(n, "data-code"))
}

// refonte-ihm case 2
func TestNotification_HTMXInvalidIDIsAnErrorOnEveryRoute(t *testing.T) {
	const bad = "bad id"
	query := "?id=" + url.QueryEscape(bad)
	routes := []struct {
		method, path string
		form         url.Values
	}{
		{http.MethodGet, "/node/panel" + query, nil},
		{http.MethodGet, "/api/v1/lightning/nodeInfo" + query, nil},
		{http.MethodGet, "/api/v1/lightning/uri" + query, nil},
		{http.MethodGet, "/api/v1/lightning/balance" + query, nil},
		{http.MethodGet, "/api/v1/lightning/channels" + query, nil},
		{http.MethodPost, "/api/v1/lightning/channel", url.Values{"id": {bad}, "pubKey": {"02ab"}, "amount": {"100000"}}},
		{http.MethodPost, "/api/v1/lightning/channel/close", url.Values{"id": {bad}, "channelPoint": {chTx1 + ":0"}}},
		{http.MethodPost, "/api/v1/lightning/peer", url.Values{"id": {bad}, "uri": {"02ab@h:9735"}}},
		{http.MethodPost, "/api/v1/lightning/invoice", url.Values{"id": {bad}, "memo": {"m"}, "amount": {"10"}}},
		{http.MethodPost, "/api/v1/lightning/payment", url.Values{"id": {bad}, "paymentRequest": {"lnbc1"}}},
		{http.MethodPost, "/api/v1/lightning/wallet/unlock", url.Values{"id": {bad}, "password": {pwd}}},
		{http.MethodPut, "/api/v1/lightning/alias", url.Values{"id": {bad}, "alias": {"bob"}, "color": {"#000000"}}},
	}
	for _, r := range routes {
		t.Run(r.method+" "+strings.Split(r.path, "?")[0], func(t *testing.T) {
			h := testsupport.NewTestHarness() // no mock: nothing may reach a node

			rr := doHTMX(h, r.method, r.path, r.form)

			n := assertToast(t, rr, "error")
			// ui-polish (I12), case 9
			assert.Empty(t, valueOf(n, "data-code"))
		})
	}
}
