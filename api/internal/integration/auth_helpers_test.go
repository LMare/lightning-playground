package integration

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	lnrpc "github.com/Lmare/lightning-playground/api/gRPC/github.com/lightningnetwork/lnd/lnrpc"
	accountdomain "github.com/Lmare/lightning-playground/api/internal/business/account/domain"
	"github.com/Lmare/lightning-playground/api/internal/testsupport"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"golang.org/x/net/html"
)

const (
	authCookie     = "lp_auth"
	loginPath      = "/login"
	setupPath      = "/setup"
	setupNodePath  = "/setup/node"
	adminUsersPath = "/admin/users"
	accountPath    = "/account"
	logoutPath     = "/api/v1/auth/logout"
	passwordPath   = "/api/v1/auth/password"
	accountsPath   = "/api/v1/accounts"
	assignPath     = "/api/v1/accounts/node"
	streamPath     = "/api/v1/stream-event"

	userPassword = "Us3r-Passw0rd!"
)

type requestOption func(*http.Request)

// withCookies sends the cookies; a nil one (not set by an earlier response) is skipped.
func withCookies(cookies ...*http.Cookie) requestOption {
	return func(r *http.Request) {
		for _, c := range cookies {
			if c != nil {
				r.AddCookie(&http.Cookie{Name: c.Name, Value: c.Value})
			}
		}
	}
}

func withHeader(name, value string) requestOption {
	return func(r *http.Request) { r.Header.Set(name, value) }
}

func asHTMX() requestOption { return withHeader("HX-Request", "true") }

// send sends an anonymous request to the application router: unlike do, doPlain and doHTMX, it
// carries no session unless an option adds one. A non-nil form is sent as the body.
func send(h *testsupport.TestHarness, method, target string, form url.Values, options ...requestOption) *httptest.ResponseRecorder {
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req := httptest.NewRequest(method, target, body)
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if req.URL.Path == streamPath {
		// blocking handler: with an already-cancelled context it returns at once
		ctx, cancel := context.WithCancel(req.Context())
		cancel()
		req = req.WithContext(ctx)
	}
	for _, option := range options {
		option(req)
	}
	rr := httptest.NewRecorder()
	h.Router.ServeHTTP(rr, req)
	return rr
}

// cookieNamed returns the last cookie of that name set by the response (the one a browser keeps),
// nil when the response sets none.
func cookieNamed(rr *httptest.ResponseRecorder, name string) *http.Cookie {
	var found *http.Cookie
	for _, c := range rr.Result().Cookies() {
		if c.Name == name {
			found = c
		}
	}
	return found
}

func loginForm(username, password string) url.Values {
	return url.Values{"username": {username}, "password": {password}}
}

func login(h *testsupport.TestHarness, username, password string, options ...requestOption) *httptest.ResponseRecorder {
	return send(h, http.MethodPost, loginPath, loginForm(username, password), options...)
}

// loginCookie logs in and returns the session cookie.
func loginCookie(t *testing.T, h *testsupport.TestHarness, username, password string) *http.Cookie {
	t.Helper()
	rr := login(h, username, password)
	require.Equal(t, http.StatusSeeOther, rr.Code, "login of %s: %s", username, rr.Body.String())
	c := cookieNamed(rr, authCookie)
	require.NotNil(t, c, "login of %s sets %s", username, authCookie)
	require.NotEmpty(t, c.Value)
	return c
}

// sessionStatus is the status of an authenticated route that needs no node: 200 with a valid
// session, 401 otherwise.
func sessionStatus(h *testsupport.TestHarness, cookie *http.Cookie) int {
	return send(h, http.MethodGet, "/api/v1/version", nil, withCookies(cookie)).Code
}

func assertSignedIn(t *testing.T, h *testsupport.TestHarness, cookie *http.Cookie, msg string) {
	t.Helper()
	assert.Equal(t, http.StatusOK, sessionStatus(h, cookie), "the session must be valid: %s", msg)
}

func assertSignedOut(t *testing.T, h *testsupport.TestHarness, cookie *http.Cookie, msg string) {
	t.Helper()
	assert.Equal(t, http.StatusUnauthorized, sessionStatus(h, cookie), "the session must be rejected: %s", msg)
}

// assertRedirect checks a full page redirect.
func assertRedirect(t *testing.T, rr *httptest.ResponseRecorder, location, msg string) {
	t.Helper()
	assert.Equal(t, http.StatusSeeOther, rr.Code, msg)
	assert.Equal(t, location, rr.Header().Get("Location"), msg)
}

// knownNodes makes the node repository list the ids.
func knownNodes(h *testsupport.TestHarness, ids ...string) {
	h.MockNodeRepo.On("GetNodesIds").Return(ids, nil).Maybe()
}

// readyNodes makes every node usable.
func readyNodes(h *testsupport.TestHarness) {
	h.GrpcFactory.State.On("GetState", mock.Anything, mock.Anything).Return(&lnrpc.GetStateResponse{State: lnrpc.WalletState_SERVER_ACTIVE}, nil).Maybe()
	h.GrpcFactory.Lightning.On("GetInfo", mock.Anything, mock.Anything).Return(&lnrpc.GetInfoResponse{Alias: "alice", Color: "#ff0000"}, nil).Maybe()
}

// listedNodes returns the ids of a JSON node list.
func listedNodes(t *testing.T, rr *httptest.ResponseRecorder) []string {
	t.Helper()
	require.Equal(t, http.StatusOK, rr.Code)
	var nodes []map[string]any
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &nodes))
	ids := []string{}
	for _, n := range nodes {
		id, _ := n["id"].(string)
		ids = append(ids, id)
	}
	return ids
}

func allAccounts(t *testing.T, h *testsupport.TestHarness) []accountdomain.Account {
	t.Helper()
	accounts, err := h.AccountRepo.FindAll(context.Background())
	require.NoError(t, err)
	return accounts
}

func requireAccount(t *testing.T, h *testsupport.TestHarness, username string) accountdomain.Account {
	t.Helper()
	for _, a := range allAccounts(t, h) {
		if string(a.Username) == username {
			return a
		}
	}
	require.FailNow(t, "no account", "account %q not found", username)
	return accountdomain.Account{}
}

// parseDocument parses a whole HTML response.
func parseDocument(t *testing.T, body string) *html.Node {
	t.Helper()
	doc, err := html.Parse(strings.NewReader(body))
	require.NoError(t, err)
	return doc
}

// alertText is the text of the error shown by a page: its role="alert" elements, the client-side
// notification templates excluded.
func alertText(t *testing.T, body string) string {
	t.Helper()
	var texts []string
	for _, n := range elementsWhere(parseDocument(t, body), withValue("role", "alert")) {
		inTemplate := false
		for p := n.Parent; p != nil; p = p.Parent {
			inTemplate = inTemplate || p.Data == "template"
		}
		if text := strings.TrimSpace(textOf(n)); !inTemplate && text != "" {
			texts = append(texts, text)
		}
	}
	require.NotEmpty(t, texts, "the page must show its error in a role=\"alert\" element: %s", body)
	return strings.Join(texts, "\n")
}

// plainForm returns the HTML form that submits natively (full page POST) to action.
func plainForm(t *testing.T, doc *html.Node, action string) *html.Node {
	t.Helper()
	form := one(t, doc, func(n *html.Node) bool {
		return n.Data == "form" && valueOf(n, "action") == action
	}, "form submitting to "+action)
	assert.True(t, strings.EqualFold(valueOf(form, "method"), "post"), "the form to %s must post", action)
	return form
}

// assertFields checks that the form has the named fields, the secret ones being password inputs.
func assertFields(t *testing.T, form *html.Node, names []string, secrets ...string) {
	t.Helper()
	for _, name := range names {
		one(t, form, withValue("name", name), "field "+name)
	}
	for _, name := range secrets {
		field := one(t, form, withValue("name", name), "field "+name)
		assert.Equal(t, "password", valueOf(field, "type"), "%s must be a password input", name)
	}
}

// assertLoadsAnonymously checks every resource the page fetches by itself (assets, load triggers,
// event stream): on a public page, one that needs a session would send htmx to /login in a loop.
func assertLoadsAnonymously(t *testing.T, h *testsupport.TestHarness, body string) {
	t.Helper()
	var links []string
	for _, n := range elementsWhere(parseDocument(t, body), func(*html.Node) bool { return true }) {
		switch n.Data {
		case "script", "img":
			links = append(links, valueOf(n, "src"))
		case "link":
			links = append(links, valueOf(n, "href"))
		}
		if strings.Contains(valueOf(n, "hx-trigger"), "load") {
			links = append(links, valueOf(n, "hx-get"))
		}
		links = append(links, valueOf(n, "sse-connect"))
	}
	for _, link := range links {
		if !strings.HasPrefix(link, "/") || strings.HasPrefix(link, "//") {
			continue // absent or external
		}
		rr := send(h, http.MethodGet, link, nil, asHTMX())
		assert.Equal(t, http.StatusOK, rr.Code, "%s is loaded by a public page", link)
		assert.Empty(t, rr.Header().Get("HX-Redirect"), "%s is loaded by a public page", link)
	}
}

type appRoute struct {
	method, path string
	form         url.Values
}

func (r appRoute) name() string {
	path, _, _ := strings.Cut(r.path, "?")
	return r.method + " " + path
}

// nodeRoutes is every node-scoped route of the authorization table, with a valid request for id.
func nodeRoutes(id string) []appRoute {
	query := "?id=" + url.QueryEscape(id)
	return []appRoute{
		{http.MethodGet, "/node/panel" + query, nil},
		{http.MethodGet, "/api/v1/lightning/balance" + query, nil},
		{http.MethodGet, "/api/v1/lightning/channels" + query, nil},
		{http.MethodGet, "/api/v1/lightning/nodeInfo" + query, nil},
		{http.MethodGet, "/api/v1/lightning/uri" + query, nil},
		{http.MethodPut, "/api/v1/lightning/alias", url.Values{"id": {id}, "alias": {"bob"}, "color": {"#000000"}}},
		{http.MethodPost, "/api/v1/lightning/channel", url.Values{"id": {id}, "pubKey": {"02ab"}, "amount": {"100000"}}},
		{http.MethodPost, "/api/v1/lightning/channel/close", url.Values{"id": {id}, "channelPoint": {chTx1 + ":0"}}},
		{http.MethodPost, "/api/v1/lightning/invoice", url.Values{"id": {id}, "memo": {"m"}, "amount": {"10"}}},
		{http.MethodPost, "/api/v1/lightning/payment", url.Values{"id": {id}, "paymentRequest": {"lnbc1"}}},
		{http.MethodPost, "/api/v1/lightning/peer", url.Values{"id": {id}, "uri": {"02ab@h:9735"}}},
		{http.MethodPost, "/api/v1/lightning/wallet/create", url.Values{"id": {id}, "password": {pwd}, "confirm": {pwd}}},
		{http.MethodPost, "/api/v1/lightning/wallet/unlock", url.Values{"id": {id}, "password": {pwd}}},
	}
}

// protectedPages are the navigable pages that need a session.
var protectedPages = []string{"/", "/hello", "/node", "/node/panel?id=lnd-0", "/graph", accountPath, adminUsersPath, setupNodePath}

// apiRoutes is every API route of the authorization table.
func apiRoutes() []appRoute {
	routes := []appRoute{
		{http.MethodGet, "/api/v1/lightning/nodes", nil},
		{http.MethodGet, "/api/v1/lightning/graph", nil},
		{http.MethodGet, "/api/v1/version", nil},
		{http.MethodGet, streamPath, nil},
		{http.MethodPost, logoutPath, url.Values{}},
		{http.MethodPost, passwordPath, url.Values{"currentPassword": {testsupport.AdminPassword}, "password": {userPassword}, "confirm": {userPassword}}},
		{http.MethodPost, emailPath, url.Values{"currentPassword": {testsupport.AdminPassword}, "email": {"mallory@example.test"}}},
		{http.MethodGet, accountsPath, nil},
		{http.MethodPost, accountsPath, url.Values{"username": {"mallory"}, "password": {userPassword}, "confirm": {userPassword}, "nodeId": {""}}},
		{http.MethodPut, assignPath, url.Values{"accountId": {"any"}, "nodeId": {"lnd-1"}}},
		{http.MethodPost, invitationPath, url.Values{"accountId": {"any"}}},
		{http.MethodGet, nodePoolPath, nil},
		{http.MethodPost, nodePoolPath, url.Values{}},
		{http.MethodPost, setupWalletPath, url.Values{"password": {pwd}, "confirm": {pwd}}},
		{http.MethodGet, labelsPath, nil},
		{http.MethodPut, labelsPath, labelForm(peerA, "Mallory")},
		{http.MethodDelete, labelsPath, unlabelForm(peerA)},
	}
	for _, r := range nodeRoutes("lnd-0") {
		if strings.HasPrefix(r.path, "/api/") {
			routes = append(routes, r)
		}
	}
	return routes
}
