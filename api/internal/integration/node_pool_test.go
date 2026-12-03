package integration

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	config "github.com/Lmare/lightning-playground"
	lnrpc "github.com/Lmare/lightning-playground/api/gRPC/github.com/lightningnetwork/lnd/lnrpc"
	accountdomain "github.com/Lmare/lightning-playground/api/internal/business/account/domain"
	"github.com/Lmare/lightning-playground/api/internal/testsupport"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"golang.org/x/net/html"
)

const nodePoolPath = "/api/v1/accounts/nodes"

// poolHarness has the node repository listing lnd-0..lnd-(listed-1), the provisioner running
// `requested` nodes (lnd-0..lnd-(requested-1)) and a limit of max nodes. The admin owns lnd-0 and no
// node answers (every free node counts as "used").
func poolHarness(listed, requested, max int) *testsupport.TestHarness {
	h := testsupport.NewTestHarness(testsupport.WithConfig(func(cfg *config.Config) { cfg.MaxLndNodes = max }))
	knownNodes(h, nodeIDs(listed)...)
	h.Provisioner.SetCount(requested)
	h.GrpcFactory.Err = assert.AnError
	return h
}

func nodeIDs(n int) []string {
	ids := []string{}
	for i := 0; i < n; i++ {
		ids = append(ids, "lnd-"+string(rune('0'+i)))
	}
	return ids
}

// relist changes the nodes the node repository lists (the sidecar delivered the new node).
func relist(h *testsupport.TestHarness, ids ...string) {
	h.MockNodeRepo.ExpectedCalls = nil
	knownNodes(h, ids...)
}

type poolView struct {
	Count        int      `json:"count"`
	Max          int      `json:"max"`
	Free         []string `json:"free"`
	Starting     []string `json:"starting"`
	Provisioning string   `json:"provisioning"`
}

func readPool(t *testing.T, rr *httptest.ResponseRecorder) poolView {
	t.Helper()
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	assertJSON(t, rr)
	var p poolView
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &p))
	return p
}

func assertJSON(t *testing.T, rr *httptest.ResponseRecorder) {
	t.Helper()
	assert.Contains(t, rr.Header().Get("Content-Type"), "application/json")
	assert.Contains(t, rr.Header().Values("Vary"), "HX-Request")
}

func addNode(h *testsupport.TestHarness, options ...requestOption) *httptest.ResponseRecorder {
	return send(h, http.MethodPost, nodePoolPath, url.Values{}, append(options, withCookies(h.AdminCookie()))...)
}

// assertErrorToast checks an HTMX refusal: an error notification, whatever the status.
func assertErrorToast(t *testing.T, rr *httptest.ResponseRecorder) string {
	t.Helper()
	wrappers := elementsWhere(parseHTML(t, rr.Body.String()), withValue("hx-swap-oob", "beforeend:#notifications"))
	require.Len(t, wrappers, 1, rr.Body.String())
	n := assertNotification(t, wrappers[0], "error")
	text := strings.TrimSpace(textOf(n))
	assert.NotEmpty(t, text)
	return text
}

// new-user-node case 1
func TestNodePool_AdminSeesFreeAndStartingNodes(t *testing.T) {
	h := poolHarness(4, 5, 8)
	h.CreateAccount("alice", userPassword, accountdomain.RoleUser, "lnd-1")

	p := readPool(t, send(h, http.MethodGet, nodePoolPath, nil, withCookies(h.AdminCookie())))

	assert.ElementsMatch(t, []string{"lnd-2", "lnd-3"}, p.Free)
	assert.Equal(t, []string{"lnd-4"}, p.Starting)
	assert.Equal(t, 5, p.Count)
	assert.Equal(t, 8, p.Max)
	assert.Equal(t, "starting", p.Provisioning)
}

// new-user-node case 2
func TestNodePool_AdminAddsANode(t *testing.T) {
	h := poolHarness(4, 4, 8)

	rr := addNode(h)

	require.Equal(t, http.StatusAccepted, rr.Code, rr.Body.String())
	assertJSON(t, rr)
	var body map[string]string
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &body))
	assert.Equal(t, "lnd-4", body["nodeId"])
	assert.Equal(t, "starting", body["state"])
	assert.Equal(t, []int{4}, h.Provisioner.AddCalls())
}

// new-user-node case 3: the double click.
func TestNodePool_ASecondClickIsRefused(t *testing.T) {
	for kind, options := range clientKinds {
		t.Run(kind, func(t *testing.T) {
			h := poolHarness(4, 4, 8)
			require.Equal(t, http.StatusAccepted, addNode(h).Code)

			rr := addNode(h, options...)

			if kind == "htmx" {
				assertErrorToast(t, rr)
			} else {
				assert.Equal(t, http.StatusConflict, rr.Code)
			}
			assert.Equal(t, []int{4}, h.Provisioner.AddCalls(), "no second node")
			assert.Equal(t, 5, h.Provisioner.Count())
		})
	}
}

// new-user-node case 3: simultaneous requests (two tabs, two api replicas) add one node only.
func TestNodePool_ConcurrentRequestsAddOneNode(t *testing.T) {
	h := poolHarness(4, 4, 8)
	cookie := h.AdminCookie()
	const clients = 12
	codes := make(chan int, clients)
	var wg sync.WaitGroup
	for i := 0; i < clients; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			codes <- send(h, http.MethodPost, nodePoolPath, url.Values{}, withCookies(cookie)).Code
		}()
	}
	wg.Wait()
	close(codes)

	accepted, refused := 0, 0
	for code := range codes {
		switch code {
		case http.StatusAccepted:
			accepted++
		case http.StatusConflict:
			refused++
		default:
			t.Errorf("unexpected status %d", code)
		}
	}
	assert.Equal(t, 1, accepted)
	assert.Equal(t, clients-1, refused)
	assert.Equal(t, 5, h.Provisioner.Count(), "exactly one node more")
}

// new-user-node case 4: another api instance won the race.
func TestNodePool_ConflictOfTheProvisionerIsRefused(t *testing.T) {
	h := poolHarness(4, 4, 8)
	h.Provisioner.SetAddError(accountdomain.ErrProvisioningConflict)

	rr := addNode(h)
	htmx := addNode(h, asHTMX())

	assert.Equal(t, http.StatusConflict, rr.Code)
	assert.NotEmpty(t, strings.TrimSpace(rr.Body.String()), "a readable message")
	assertErrorToast(t, htmx)
	assert.Equal(t, 4, h.Provisioner.Count())
}

// new-user-node case 5
func TestNodePool_LimitIsEnforced(t *testing.T) {
	h := poolHarness(4, 4, 4)

	rr := addNode(h)
	htmx := addNode(h, asHTMX())
	p := readPool(t, send(h, http.MethodGet, nodePoolPath, nil, withCookies(h.AdminCookie())))

	assert.Equal(t, http.StatusConflict, rr.Code)
	assertErrorToast(t, htmx)
	assert.Empty(t, h.Provisioner.AddCalls())
	assert.Equal(t, "limit_reached", p.Provisioning)
	assert.Equal(t, 4, p.Max)
}

// new-user-node case 6: docker compose, nodes are fixed.
func TestNodePool_FixedNodesPlatformIsUnsupported(t *testing.T) {
	h := testsupport.NewTestHarness(testsupport.WithFixedNodeProvisioner())
	knownNodes(h, "lnd-0", "lnd-1")
	h.GrpcFactory.Err = assert.AnError
	admin := withCookies(h.AdminCookie())

	p := readPool(t, send(h, http.MethodGet, nodePoolPath, nil, admin))
	rr := send(h, http.MethodPost, nodePoolPath, url.Values{}, admin)
	htmx := send(h, http.MethodPost, nodePoolPath, url.Values{}, admin, asHTMX())
	fragment := send(h, http.MethodGet, accountsPath, nil, admin, asHTMX())

	assert.Equal(t, "unsupported", p.Provisioning)
	assert.Equal(t, http.StatusNotImplemented, rr.Code)
	assertErrorToast(t, htmx)
	require.Equal(t, http.StatusOK, fragment.Code)
	assert.Empty(t, elementsWhere(parseHTML(t, fragment.Body.String()), withValue("hx-post", nodePoolPath)),
		"nothing offers to add a node")
	assert.Contains(t, fragment.Body.String(), "lnd-1", "the page still lists the free nodes")
}

// new-user-node case 7: only the admin reads or triggers the pool.
func TestNodePool_RegularUsersAreForbidden(t *testing.T) {
	for kind, options := range clientKinds {
		t.Run(kind, func(t *testing.T) {
			h := poolHarness(4, 4, 8)
			cookie := h.LoginAs(accountdomain.RoleUser, "lnd-1")

			get := send(h, http.MethodGet, nodePoolPath, nil, append(options, withCookies(cookie))...)
			post := send(h, http.MethodPost, nodePoolPath, url.Values{}, append(options, withCookies(cookie))...)

			assert.Equal(t, http.StatusForbidden, get.Code)
			assert.Equal(t, http.StatusForbidden, post.Code)
			assert.Zero(t, h.Provisioner.Calls(), "the platform is never asked")
			assert.Equal(t, 4, h.Provisioner.Count())
		})
	}
}

// new-user-node case 8
func TestNodePool_HTMXAddAnnouncesTheNode(t *testing.T) {
	h := poolHarness(4, 4, 8)

	ok := addNode(h, asHTMX())

	require.Equal(t, http.StatusOK, ok.Code)
	n := assertToast(t, ok, "success")
	assert.Contains(t, textOf(n), "lnd-4")
	assert.Contains(t, ok.Header().Get("HX-Trigger"), "accounts-changed")

	refused := addNode(h, asHTMX())
	assertErrorToast(t, refused)
	assert.NotContains(t, refused.Header().Get("HX-Trigger"), "accounts-changed")
}

func selectOptions(t *testing.T, doc *html.Node) []string {
	t.Helper()
	values := []string{}
	for _, o := range elementsWhere(doc, withTag("option")) {
		values = append(values, valueOf(o, "value"))
	}
	return values
}

// new-user-node case 9
func TestNodePool_FragmentShowsStartingNodesAndPollsThem(t *testing.T) {
	h := poolHarness(4, 5, 8)
	h.CreateAccount("alice", userPassword, accountdomain.RoleUser, "lnd-1")

	rr := send(h, http.MethodGet, accountsPath, nil, withCookies(h.AdminCookie()), asHTMX())

	require.Equal(t, http.StatusOK, rr.Code)
	doc := parseHTML(t, rr.Body.String())
	assert.Contains(t, rr.Body.String(), "lnd-4", "the starting node is named")
	assert.NotContains(t, selectOptions(t, doc), "lnd-4", "a starting node cannot be assigned")

	var polls []*html.Node
	for _, n := range elementsWhere(doc, withAttribute("hx-get")) {
		if strings.HasPrefix(valueOf(n, "hx-get"), nodePoolPath) {
			polls = append(polls, n)
		}
	}
	require.Len(t, polls, 1, "one element polls the pool")
	target, err := url.Parse(valueOf(polls[0], "hx-get"))
	require.NoError(t, err)
	assert.Equal(t, nodePoolPath, target.Path)
	assert.Equal(t, "lnd-4", target.Query().Get("starting"))
	assert.Equal(t, "none", valueOf(polls[0], "hx-swap"))
	assert.Contains(t, valueOf(polls[0], "hx-trigger"), "every")
	assert.Empty(t, elementsWhere(doc, withValue("hx-post", nodePoolPath)), "no add button while a node starts")
}

// new-user-node case 9
func TestNodePool_FragmentOffersToAddANodeWhenNothingStarts(t *testing.T) {
	h := poolHarness(4, 4, 8)

	rr := send(h, http.MethodGet, accountsPath, nil, withCookies(h.AdminCookie()), asHTMX())

	require.Equal(t, http.StatusOK, rr.Code)
	doc := parseHTML(t, rr.Body.String())
	assert.NotEmpty(t, elementsWhere(doc, withValue("hx-post", nodePoolPath)), "an element posts to add a node")
	for _, n := range elementsWhere(doc, withAttribute("hx-get")) {
		assert.False(t, strings.HasPrefix(valueOf(n, "hx-get"), nodePoolPath), "nothing to poll")
	}
}

// new-user-node case 9: at the limit the button is gone.
func TestNodePool_FragmentHasNoButtonAtTheLimit(t *testing.T) {
	h := poolHarness(4, 4, 4)

	rr := send(h, http.MethodGet, accountsPath, nil, withCookies(h.AdminCookie()), asHTMX())

	require.Equal(t, http.StatusOK, rr.Code)
	assert.Empty(t, elementsWhere(parseHTML(t, rr.Body.String()), withValue("hx-post", nodePoolPath)))
}

// new-user-node case 10
func TestNodePool_PollTellsWhenAStartingNodeIsReady(t *testing.T) {
	h := poolHarness(4, 5, 8)
	admin := withCookies(h.AdminCookie())
	poll := func() *httptest.ResponseRecorder {
		return send(h, http.MethodGet, nodePoolPath+"?starting=lnd-4", nil, admin, asHTMX())
	}

	waiting := poll()
	assert.Equal(t, http.StatusNoContent, waiting.Code)
	assert.Empty(t, waiting.Header().Get("HX-Trigger"))

	relist(h, "lnd-0", "lnd-1", "lnd-2", "lnd-3", "lnd-4")
	ready := poll()
	assert.Equal(t, http.StatusNoContent, ready.Code)
	assert.Contains(t, ready.Header().Get("HX-Trigger"), "accounts-changed")
	assert.Empty(t, ready.Body.String())
}

// new-user-node case 11: a free node that holds a wallet is shown apart, and stays assignable.
func TestNodePool_UsedNodesAreShownApartButAssignable(t *testing.T) {
	h := testsupport.NewTestHarness(testsupport.WithConfig(func(cfg *config.Config) { cfg.MaxLndNodes = 8 }))
	knownNodes(h, "lnd-0", "lnd-1", "lnd-2", "lnd-3")
	h.Provisioner.SetCount(4)
	h.GrpcFactory.Lightning.On("GetInfo", mock.Anything, mock.Anything).Return(&lnrpc.GetInfoResponse{Alias: "n", Color: "#ff0000"}, nil).Maybe()
	h.GrpcFactory.State.On("GetState", mock.Anything, mock.Anything).Return(&lnrpc.GetStateResponse{State: lnrpc.WalletState_NON_EXISTING}, nil).Maybe()
	locked := &testsupport.MockStateClient{}
	locked.On("GetState", mock.Anything, mock.Anything).Return(&lnrpc.GetStateResponse{State: lnrpc.WalletState_LOCKED}, nil).Maybe()
	h.GrpcFactory.StateByAddress = map[string]*testsupport.MockStateClient{lnd2Address: locked}
	h.CreateAccount("alice", userPassword, accountdomain.RoleUser, "lnd-1")
	bob := h.CreateAccount("bob", userPassword, accountdomain.RoleUser, "")
	admin := withCookies(h.AdminCookie())

	rr := send(h, http.MethodGet, accountsPath, nil, admin, asHTMX())

	require.Equal(t, http.StatusOK, rr.Code)
	doc := parseHTML(t, rr.Body.String())
	create := one(t, doc, withValue("id", "new-user-node"), "#new-user-node")
	direct, grouped := []string{}, []string{}
	for _, o := range elementsWhere(create, withTag("option")) {
		if o.Parent.Data == "optgroup" {
			grouped = append(grouped, valueOf(o, "value"))
		} else {
			direct = append(direct, valueOf(o, "value"))
		}
	}
	assert.Contains(t, direct, "lnd-3", "a fresh node is a direct option")
	assert.NotContains(t, direct, "lnd-2")
	assert.Equal(t, []string{"lnd-2"}, grouped, "a node holding a wallet is in the optgroup")
	for _, group := range elementsWhere(create, withTag("optgroup")) {
		assert.NotEmpty(t, strings.TrimSpace(valueOf(group, "label")), "the group is named")
	}

	assertAccepted(t, send(h, http.MethodPut, assignPath, assignForm(bob.ID, "lnd-2"), admin), "explicit assignment")
	assert.Equal(t, "lnd-2", requireAccount(t, h, "bob").NodeID)
}

// new-user-node case 12: the whole flow, from the click to the user's own node.
func TestNodePool_NewNodeBecomesAUsersNode(t *testing.T) {
	h := poolHarness(4, 4, 8)
	admin := withCookies(h.AdminCookie())
	require.Equal(t, http.StatusAccepted, addNode(h).Code)

	early := send(h, http.MethodPost, accountsPath, newUserForm("dave", userPassword, userPassword, "lnd-4"), admin)
	assert.GreaterOrEqual(t, early.Code, http.StatusBadRequest, "a starting node cannot be assigned")
	assert.Empty(t, allAccountsNamed(t, h, "dave"))

	relist(h, "lnd-0", "lnd-1", "lnd-2", "lnd-3", "lnd-4")
	created := send(h, http.MethodPost, accountsPath, newUserForm("dave", userPassword, userPassword, "lnd-4"), admin)

	assertAccepted(t, created, "creation on the new node")
	assert.Equal(t, "lnd-4", requireAccount(t, h, "dave").NodeID)
	cookie := loginCookie(t, h, "dave", userPassword)
	assert.Equal(t, []string{"lnd-4"}, listedNodes(t, send(h, http.MethodGet, "/api/v1/lightning/nodes", nil, withCookies(cookie))))
}

func allAccountsNamed(t *testing.T, h *testsupport.TestHarness, username string) []accountdomain.Account {
	t.Helper()
	found := []accountdomain.Account{}
	for _, a := range allAccounts(t, h) {
		if string(a.Username) == username {
			found = append(found, a)
		}
	}
	return found
}

// new-user-node case 13: a provisioner that fails does not break the page.
func TestNodePool_ProvisionerFailureIsContained(t *testing.T) {
	h := poolHarness(3, 3, 8)
	h.Provisioner.SetRequestedError(assert.AnError)
	admin := withCookies(h.AdminCookie())

	list := send(h, http.MethodGet, accountsPath, nil, admin)
	fragment := send(h, http.MethodGet, accountsPath, nil, admin, asHTMX())
	p := readPool(t, send(h, http.MethodGet, nodePoolPath, nil, admin))
	post := send(h, http.MethodPost, nodePoolPath, url.Values{}, admin)
	htmx := send(h, http.MethodPost, nodePoolPath, url.Values{}, admin, asHTMX())

	assert.Equal(t, http.StatusOK, list.Code)
	require.Equal(t, http.StatusOK, fragment.Code)
	assert.Contains(t, fragment.Body.String(), "lnd-1", "free nodes are still listed")
	assert.Equal(t, "unavailable", p.Provisioning)
	assert.Equal(t, http.StatusInternalServerError, post.Code)
	assert.NotContains(t, post.Body.String(), assert.AnError.Error(), "the cause is not echoed")
	assert.NotContains(t, assertErrorToast(t, htmx), assert.AnError.Error())
	assert.Empty(t, h.Provisioner.AddCalls())
}
