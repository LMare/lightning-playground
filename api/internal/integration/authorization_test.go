package integration

import (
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

const lnd1Address = "lnd-1.lnd.test:10009"

// both ways a client calls a route
var clientKinds = map[string][]requestOption{"htmx": {asHTMX()}, "plain": nil}

// users-admin case 10
func TestAuthz_AdminSeesEveryNodeAndOpensAnyPanel(t *testing.T) {
	h := testsupport.NewTestHarness()
	knownNodes(h, "lnd-0", "lnd-1", "lnd-2")
	readyNodes(h)

	assert.Equal(t, []string{"lnd-0", "lnd-1", "lnd-2"}, listedNodes(t, do(h, http.MethodGet, "/api/v1/lightning/nodes", nil)))
	html := doHTMX(h, http.MethodGet, "/api/v1/lightning/nodes", nil).Body.String()
	for _, id := range []string{"lnd-0", "lnd-1", "lnd-2"} {
		assert.Contains(t, html, `data-id="`+id+`"`)
		panel := doHTMX(h, http.MethodGet, "/node/panel?id="+id, nil)
		assert.Equal(t, http.StatusOK, panel.Code, id)
		assert.Contains(t, tagContaining(panel.Body.String(), `id="selected-node"`), `value="`+id+`"`)
	}
}

// users-admin case 11
func TestAuthz_UserListsOnlyTheirNode(t *testing.T) {
	h := testsupport.NewTestHarness()
	knownNodes(h, "lnd-0", "lnd-1", "lnd-2")
	readyNodes(h)
	newBakery(h) // a user reaches their node with a baked macaroon
	cookie := h.LoginAs(accountdomain.RoleUser, "lnd-1")

	js := send(h, http.MethodGet, "/api/v1/lightning/nodes", nil, withCookies(cookie))
	assert.Equal(t, []string{"lnd-1"}, listedNodes(t, js))

	for _, query := range []string{"", "?selected=lnd-0"} {
		rr := send(h, http.MethodGet, "/api/v1/lightning/nodes"+query, nil, withCookies(cookie), asHTMX())
		require.Equal(t, http.StatusOK, rr.Code)
		body := rr.Body.String()
		assert.Contains(t, body, `data-id="lnd-1"`)
		assert.NotContains(t, body, "lnd-0", query)
		assert.NotContains(t, body, "lnd-2", query)
	}

	require.NotEmpty(t, h.GrpcFactory.Connections)
	for _, conn := range h.GrpcFactory.Connections {
		assert.Equal(t, lnd1Address, conn.Address, "the other nodes are not even queried")
	}
}

// assertForbiddenEverywhere calls every node-scoped route for id: 403, and no node is reached.
func assertForbiddenEverywhere(t *testing.T, ownNode, id string) {
	t.Helper()
	for kind, options := range clientKinds {
		for _, r := range nodeRoutes(id) {
			t.Run(kind+" "+r.name()+" "+id, func(t *testing.T) {
				h := testsupport.NewTestHarness()
				h.GrpcFactory.Err = assert.AnError // a request that gets through fails without a call
				cookie := h.LoginAs(accountdomain.RoleUser, ownNode)

				rr := send(h, r.method, r.path, r.form, append(options, withCookies(cookie))...)

				assert.Equal(t, http.StatusForbidden, rr.Code)
				assert.Empty(t, h.GrpcFactory.Connections, "no gRPC connection may be opened")
				assert.Empty(t, rr.Header().Get("HX-Trigger"))
				assert.Empty(t, rr.Header().Get("HX-Trigger-After-Swap"))
			})
		}
	}
}

// users-admin case 12
func TestAuthz_UserIsForbiddenOnAnotherNode(t *testing.T) {
	assertForbiddenEverywhere(t, "lnd-1", "lnd-0")
}

// users-admin case 12: the node that is checked is the node that is used.
func TestAuthz_NodeIDCannotBeSmuggled(t *testing.T) {
	for _, r := range nodeRoutes("lnd-0") {
		if r.method == http.MethodGet {
			continue
		}
		for name, ids := range map[string]struct{ query, body string }{
			"own node in query":   {"lnd-1", "lnd-0"},
			"other node in query": {"lnd-0", "lnd-1"},
		} {
			t.Run(r.name()+" "+name, func(t *testing.T) {
				h := testsupport.NewTestHarness()
				h.GrpcFactory.Err = assert.AnError
				cookie := h.LoginAs(accountdomain.RoleUser, "lnd-1")
				form := url.Values{}
				for k, v := range r.form {
					form[k] = v
				}
				form.Set("id", ids.body)

				send(h, r.method, r.path+"?id="+ids.query, form, withCookies(cookie))

				for _, conn := range h.GrpcFactory.Connections {
					assert.Equal(t, lnd1Address, conn.Address)
				}
			})
		}
	}
}

// users-admin case 13
func TestAuthz_UserDrivesTheirOwnNode(t *testing.T) {
	h := testsupport.NewTestHarness()
	readyNodes(h)
	h.GrpcFactory.Lightning.On("ListChannels", mock.Anything, mock.Anything).Return(&lnrpc.ListChannelsResponse{}, nil)
	h.GrpcFactory.Lightning.On("PendingChannels", mock.Anything, mock.Anything).Return(&lnrpc.PendingChannelsResponse{}, nil)
	h.GrpcFactory.Lightning.On("ConnectPeer", mock.Anything, mock.Anything).Return(&lnrpc.ConnectPeerResponse{}, nil)
	newBakery(h) // a user reaches their node with a baked macaroon
	cookie := h.LoginAs(accountdomain.RoleUser, "lnd-1")

	panel := send(h, http.MethodGet, "/node/panel?id=lnd-1", nil, withCookies(cookie), asHTMX())
	assert.Equal(t, http.StatusOK, panel.Code)
	assert.Contains(t, tagContaining(panel.Body.String(), `id="selected-node"`), `value="lnd-1"`)

	channels := send(h, http.MethodGet, channelsPath+"?id=lnd-1", nil, withCookies(cookie))
	assert.Equal(t, http.StatusOK, channels.Code)
	assert.JSONEq(t, "[]", channels.Body.String())

	peer := send(h, http.MethodPost, addPeerPath, url.Values{"id": {"lnd-1"}, "uri": {"02ab@h:9735"}}, withCookies(cookie))
	assert.Equal(t, http.StatusNoContent, peer.Code)
	h.GrpcFactory.Lightning.AssertCalled(t, "ConnectPeer", mock.Anything, mock.Anything)

	require.NotEmpty(t, h.GrpcFactory.Connections)
	for _, conn := range h.GrpcFactory.Connections {
		assert.Equal(t, lnd1Address, conn.Address)
	}
}

// users-admin case 13: no node-scoped route of the table refuses the user their own node.
func TestAuthz_EveryNodeRouteLetsTheOwnerThrough(t *testing.T) {
	for _, r := range nodeRoutes("lnd-1") {
		t.Run(r.name(), func(t *testing.T) {
			h := testsupport.NewTestHarness()
			h.GrpcFactory.Err = assert.AnError
			cookie := h.LoginAs(accountdomain.RoleUser, "lnd-1")

			rr := send(h, r.method, r.path, r.form, withCookies(cookie))

			assert.NotContains(t, []int{http.StatusUnauthorized, http.StatusForbidden}, rr.Code)
			require.NotEmpty(t, h.GrpcFactory.Connections, "the request must reach the node")
			assert.Equal(t, lnd1Address, h.GrpcFactory.Connections[0].Address)
		})
	}
}

// users-admin case 14
func TestAuthz_UserWithoutNodeSeesAnEmptyList(t *testing.T) {
	h := testsupport.NewTestHarness()
	knownNodes(h, "lnd-0", "lnd-1")
	h.GrpcFactory.Err = assert.AnError
	cookie := h.LoginAs(accountdomain.RoleUser, "")

	js := send(h, http.MethodGet, "/api/v1/lightning/nodes", nil, withCookies(cookie))
	assert.Equal(t, http.StatusOK, js.Code)
	assert.JSONEq(t, "[]", js.Body.String())

	html := send(h, http.MethodGet, "/api/v1/lightning/nodes", nil, withCookies(cookie), asHTMX())
	assert.Equal(t, http.StatusOK, html.Code)
	assert.NotContains(t, html.Body.String(), "data-id=")
	assert.Empty(t, h.GrpcFactory.Connections)
}

// users-admin case 14
func TestAuthz_UserWithoutNodeIsForbiddenOnEveryNode(t *testing.T) {
	for _, id := range []string{"lnd-0", "lnd-1"} {
		assertForbiddenEverywhere(t, "", id)
	}
}

// users-admin authorization table: the routes open to every signed-in user.
func TestAuthz_CommonRoutesAreOpenToEveryUser(t *testing.T) {
	h := testsupport.NewTestHarness()
	cookie := h.LoginAs(accountdomain.RoleUser, "")

	for _, path := range []string{"/", "/hello", "/node", "/api/v1/version"} {
		assert.Equal(t, http.StatusOK, send(h, http.MethodGet, path, nil, withCookies(cookie)).Code, path)
	}
	stream := send(h, http.MethodGet, streamPath, nil, withCookies(cookie))
	assert.Equal(t, http.StatusOK, stream.Code)
	assert.True(t, strings.HasPrefix(stream.Header().Get("Content-Type"), "text/event-stream"))
}
