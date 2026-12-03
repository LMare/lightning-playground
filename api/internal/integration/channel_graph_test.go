package integration

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"

	lnrpc "github.com/Lmare/lightning-playground/api/gRPC/github.com/lightningnetwork/lnd/lnrpc"
	accountdomain "github.com/Lmare/lightning-playground/api/internal/business/account/domain"
	"github.com/Lmare/lightning-playground/api/internal/business/lightning/domain"
	"github.com/Lmare/lightning-playground/api/internal/testsupport"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"golang.org/x/net/html"
)

// channel-graph: the page /graph and the fragment GET /api/v1/lightning/graph.
//
// The network of the tests (the three nodes of the harness, lnd-0 is A, lnd-1 is B, lnd-2 is C):
//
//	ch1  chTx1:0  node1 A, node2 B, capacity 1 000 000   A holds 700 000, B holds 290 000
//	ch2  chTx2:1  node1 B, node2 C, capacity   500 000   B holds 300 000, C holds 190 000
//	ch3  chTx3:2  node1 C, node2 A, capacity   200 000   C holds  90 000, A holds 100 000
//
// Every node knows the three channels (gossip). Each one only reads the balances of its own.

const (
	graphPath = "/api/v1/lightning/graph"
	graphPage = "/graph"

	lnd0Address = "lnd-0.lnd.test:10009"
)

var (
	graphChTx4 = strings.Repeat("d4", 32)

	// a peer that is not in the gossip graph
	peerD = "03" + strings.Repeat("d4", 15) + strings.Repeat("3c", 17)
)

func graphGossip() *lnrpc.ChannelGraph {
	return &lnrpc.ChannelGraph{
		Nodes: []*lnrpc.LightningNode{
			{PubKey: peerA, Alias: "alice", Color: "#ff0000"},
			{PubKey: peerB, Alias: "bob", Color: "#00ff00"},
			{PubKey: peerC, Alias: "carol", Color: "#0000ff"},
		},
		Edges: []*lnrpc.ChannelEdge{
			{ChannelId: 1, ChanPoint: chTx1 + ":0", Node1Pub: peerA, Node2Pub: peerB, Capacity: 1000000},
			{ChannelId: 2, ChanPoint: chTx2 + ":1", Node1Pub: peerB, Node2Pub: peerC, Capacity: 500000},
			{ChannelId: 3, ChanPoint: chTx3 + ":2", Node1Pub: peerC, Node2Pub: peerA, Capacity: 200000},
		},
	}
}

func openChannel(point, remote string, capacity, local, remoteBalance int64) *lnrpc.Channel {
	return &lnrpc.Channel{ChannelPoint: point, RemotePubkey: remote, Capacity: capacity, LocalBalance: local, RemoteBalance: remoteBalance, Active: true}
}

// nodeOptions tune what a mocked node answers.
type nodeOptions struct {
	pending *lnrpc.PendingChannelsResponse
	failing string       // the RPC that fails
	record  func(string) // called by every RPC, with its name
}

// installGraphNode makes m answer as one node: its identity, the gossip graph, its channels.
func installGraphNode(m *testsupport.MockLightningClient, self, alias string, gossip *lnrpc.ChannelGraph, channels []*lnrpc.Channel, opts nodeOptions) {
	if opts.pending == nil {
		opts.pending = &lnrpc.PendingChannelsResponse{}
	}
	answers := map[string]any{
		"GetInfo":         &lnrpc.GetInfoResponse{IdentityPubkey: self, Alias: alias},
		"DescribeGraph":   gossip,
		"ListChannels":    &lnrpc.ListChannelsResponse{Channels: channels},
		"PendingChannels": opts.pending,
	}
	for method, answer := range answers {
		call := m.On(method, mock.Anything, mock.Anything)
		if opts.record != nil {
			call = call.Run(func(mock.Arguments) { opts.record(method) })
		}
		if method == opts.failing {
			call.Return(nil, errors.New("rpc down: 10.0.0.9 secret-detail")).Maybe()
		} else {
			call.Return(answer, nil).Maybe()
		}
	}
}

// graphNodeMock is a new mocked node.
func graphNodeMock(self, alias string, gossip *lnrpc.ChannelGraph, channels []*lnrpc.Channel, pending *lnrpc.PendingChannelsResponse) *testsupport.MockLightningClient {
	m := &testsupport.MockLightningClient{}
	installGraphNode(m, self, alias, gossip, channels, nodeOptions{pending: pending})
	return m
}

var (
	channelsOfA = func() []*lnrpc.Channel {
		return []*lnrpc.Channel{openChannel(chTx1+":0", peerB, 1000000, 700000, 290000), openChannel(chTx3+":2", peerC, 200000, 100000, 90000)}
	}
	channelsOfB = func() []*lnrpc.Channel {
		return []*lnrpc.Channel{openChannel(chTx1+":0", peerA, 1000000, 290000, 700000), openChannel(chTx2+":1", peerC, 500000, 300000, 190000)}
	}
	channelsOfC = func() []*lnrpc.Channel {
		return []*lnrpc.Channel{openChannel(chTx2+":1", peerB, 500000, 190000, 300000), openChannel(chTx3+":2", peerA, 200000, 90000, 100000)}
	}
)

// adminNetwork makes the three nodes ready, each with its own view, for the admin.
func adminNetwork(h *testsupport.TestHarness) { adminNetworkOf(h, graphGossip()) }

// adminNetworkOf is adminNetwork with the gossip graph every node knows.
func adminNetworkOf(h *testsupport.TestHarness, gossip *lnrpc.ChannelGraph) {
	knownNodes(h, "lnd-0", "lnd-1", "lnd-2")
	h.GrpcFactory.State.On("GetState", mock.Anything, mock.Anything).Return(&lnrpc.GetStateResponse{State: lnrpc.WalletState_SERVER_ACTIVE}, nil).Maybe()
	h.GrpcFactory.LightningByAddress = map[string]*testsupport.MockLightningClient{
		lnd0Address: graphNodeMock(peerA, "alice", gossip, channelsOfA(), nil),
		lnd1Address: graphNodeMock(peerB, "bob", gossip, channelsOfB(), nil),
		lnd2Address: graphNodeMock(peerC, "carol", gossip, channelsOfC(), nil),
	}
}

// userNetwork makes lnd-1 (B) the only node that answers, on the default mock: a user reads it
// with a baked macaroon.
func userNetwork(h *testsupport.TestHarness) *bakery { return userNetworkWith(h, nodeOptions{}) }

func userNetworkWith(h *testsupport.TestHarness, opts nodeOptions) *bakery {
	knownNodes(h, "lnd-0", "lnd-1", "lnd-2")
	h.GrpcFactory.State.On("GetState", mock.Anything, mock.Anything).Return(&lnrpc.GetStateResponse{State: lnrpc.WalletState_SERVER_ACTIVE}, nil).Maybe()
	installGraphNode(h.GrpcFactory.Lightning, peerB, "bob", graphGossip(), channelsOfB(), opts)
	return newBakery(h)
}

type graphNodeJSON struct {
	PubKey string `json:"pubKey"`
	Alias  string `json:"alias"`
	Color  string `json:"color"`
	Label  string `json:"label"`
	NodeID string `json:"nodeId"`
	Self   bool   `json:"self"`
}

type graphChannelJSON struct {
	ChannelPoint string `json:"channelPoint"`
	Node1        string `json:"node1"`
	Node2        string `json:"node2"`
	CapacitySat  int64  `json:"capacitySat"`
	Status       string `json:"status"`
	Balance1Sat  *int64 `json:"balance1Sat"`
	Balance2Sat  *int64 `json:"balance2Sat"`
}

type graphJSON struct {
	Nodes       []graphNodeJSON    `json:"nodes"`
	Channels    []graphChannelJSON `json:"channels"`
	UnreadNodes []string           `json:"unreadNodes"`
}

func (g graphJSON) node(t *testing.T, pubKey string) graphNodeJSON {
	t.Helper()
	for _, n := range g.Nodes {
		if n.PubKey == pubKey {
			return n
		}
	}
	require.FailNow(t, "node missing", "no node %s in %+v", pubKey, g.Nodes)
	return graphNodeJSON{}
}

func (g graphJSON) channel(t *testing.T, point string) graphChannelJSON {
	t.Helper()
	var found []graphChannelJSON
	for _, c := range g.Channels {
		if c.ChannelPoint == point {
			found = append(found, c)
		}
	}
	require.Len(t, found, 1, "channel %s must appear once in %+v", point, g.Channels)
	return found[0]
}

func readGraph(t *testing.T, rr *httptest.ResponseRecorder) graphJSON {
	t.Helper()
	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	assert.Contains(t, rr.Header().Get("Content-Type"), "application/json")
	assert.Contains(t, rr.Header().Values("Vary"), "HX-Request")
	var g graphJSON
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &g), rr.Body.String())
	return g
}

func assertBalances(t *testing.T, c graphChannelJSON, one, two int64) {
	t.Helper()
	if assert.NotNil(t, c.Balance1Sat, "balance of node1 on %s", c.ChannelPoint) {
		assert.Equal(t, one, *c.Balance1Sat, "balance of node1 on %s", c.ChannelPoint)
	}
	if assert.NotNil(t, c.Balance2Sat, "balance of node2 on %s", c.ChannelPoint) {
		assert.Equal(t, two, *c.Balance2Sat, "balance of node2 on %s", c.ChannelPoint)
	}
}

// case 1
func TestGraph_PageHoldsTheRefreshingFragment(t *testing.T) {
	h := testsupport.NewTestHarness()

	rr := doPlain(h, http.MethodGet, graphPage, nil)

	assert.Equal(t, http.StatusOK, rr.Code)
	assert.Contains(t, rr.Header().Get("Content-Type"), "text/html")
	assert.Contains(t, rr.Header().Values("Vary"), "HX-Request")
	body := rr.Body.String()
	assert.True(t, strings.HasPrefix(body, "<!DOCTYPE html>"), "a full page")
	assert.True(t, activeMenuLink(body, graphPage), "the menu entry is the active one")
	assert.False(t, activeMenuLink(body, "/node"))

	doc := parseDocument(t, body)
	area := one(t, doc, withID("channel-graph"), "#channel-graph")
	assert.Equal(t, graphPath, valueOf(area, "hx-get"))
	trigger := valueOf(area, "hx-trigger")
	for _, want := range []string{"load", "node-state-changed", "every 30s", "#graph-refresh"} {
		assert.Contains(t, trigger, want)
	}
	refresh := one(t, doc, withID("graph-refresh"), "#graph-refresh")
	assert.Equal(t, "button", refresh.Data)
}

// case 1
func TestGraph_PageIsAFragmentForHTMX(t *testing.T) {
	h := testsupport.NewTestHarness()

	rr := doHTMX(h, http.MethodGet, graphPage, nil)

	assertFragmentOnly(t, rr, graphPage)
	one(t, parseHTML(t, rr.Body.String()), withID("channel-graph"), "#channel-graph")
}

// case 1: the menu link of the page and the link of the fragment resolve.
func TestGraph_LinksResolve(t *testing.T) {
	h := testsupport.NewTestHarness()
	adminNetwork(h)
	menu := doPlain(h, http.MethodGet, "/node", nil).Body.String()
	require.True(t, activeMenuLink(menu, "/node"))
	assert.Contains(t, menu, `hx-get="`+graphPage+`"`, "the menu links to the page")

	assert.Equal(t, http.StatusOK, doHTMX(h, http.MethodGet, graphPage, nil).Code)
	assert.Equal(t, http.StatusOK, doHTMX(h, http.MethodGet, graphPath, nil).Code)
}

// case 2
func TestGraph_AdminSeesTheUnionOfEveryNodeWithTheirBalances(t *testing.T) {
	h := testsupport.NewTestHarness()
	adminNetwork(h)

	g := readGraph(t, doPlain(h, http.MethodGet, graphPath, nil))

	assert.Len(t, g.Nodes, 3)
	assert.Len(t, g.Channels, 3, "each channel once")
	assert.Empty(t, g.UnreadNodes)
	for pubKey, node := range map[string]string{peerA: "lnd-0", peerB: "lnd-1", peerC: "lnd-2"} {
		assert.Equal(t, node, g.node(t, pubKey).NodeID)
	}
	assert.Equal(t, "alice", g.node(t, peerA).Alias)
	assert.Equal(t, "#ff0000", g.node(t, peerA).Color)

	ch1, ch2, ch3 := g.channel(t, chTx1+":0"), g.channel(t, chTx2+":1"), g.channel(t, chTx3+":2")
	assert.Equal(t, []string{peerA, peerB}, []string{ch1.Node1, ch1.Node2})
	assert.EqualValues(t, 1000000, ch1.CapacitySat)
	assert.Equal(t, "active", ch1.Status)
	assertBalances(t, ch1, 700000, 290000)
	assertBalances(t, ch2, 300000, 190000)
	// the endpoint that lists ch3 (node2 A, or node1 C) is the other way round in the gossip
	assert.Equal(t, []string{peerC, peerA}, []string{ch3.Node1, ch3.Node2})
	assertBalances(t, ch3, 90000, 100000)
}

// case 2: the same data in HTML for the same request; both are one route.
func TestGraph_VaryAndContentTypeFollowTheClient(t *testing.T) {
	h := testsupport.NewTestHarness()
	adminNetwork(h)

	htmx := doHTMX(h, http.MethodGet, graphPath, nil)

	assert.Equal(t, http.StatusOK, htmx.Code)
	assert.Contains(t, htmx.Header().Get("Content-Type"), "text/html")
	assert.Contains(t, htmx.Header().Values("Vary"), "HX-Request")
}

// case 3
func TestGraph_PendingAndClosingChannelsCarryTheirState(t *testing.T) {
	h := testsupport.NewTestHarness()
	adminNetwork(h)
	// A has a pending channel with D, who is not in the gossip; B is closing ch2 with C, who no
	// longer lists it.
	h.GrpcFactory.LightningByAddress[lnd0Address] = graphNodeMock(peerA, "alice", graphGossip(), channelsOfA(), &lnrpc.PendingChannelsResponse{
		PendingOpenChannels: []*lnrpc.PendingChannelsResponse_PendingOpenChannel{{Channel: &lnrpc.PendingChannelsResponse_PendingChannel{
			RemoteNodePub: peerD, ChannelPoint: graphChTx4 + ":0", Capacity: 300000, LocalBalance: 250000, RemoteBalance: 40000,
		}}},
	})
	h.GrpcFactory.LightningByAddress[lnd1Address] = graphNodeMock(peerB, "bob", graphGossip(), channelsOfB()[:1], &lnrpc.PendingChannelsResponse{
		WaitingCloseChannels: []*lnrpc.PendingChannelsResponse_WaitingCloseChannel{{Channel: &lnrpc.PendingChannelsResponse_PendingChannel{
			RemoteNodePub: peerC, ChannelPoint: chTx2 + ":1", Capacity: 500000, LocalBalance: 300000, RemoteBalance: 190000,
		}}},
	})
	h.GrpcFactory.LightningByAddress[lnd2Address] = graphNodeMock(peerC, "carol", graphGossip(), channelsOfC()[1:], nil)

	g := readGraph(t, doPlain(h, http.MethodGet, graphPath, nil))

	pending := g.channel(t, graphChTx4+":0")
	assert.Equal(t, "pending_open", pending.Status)
	assert.ElementsMatch(t, []string{peerA, peerD}, []string{pending.Node1, pending.Node2})
	assert.Equal(t, peerD, g.node(t, peerD).PubKey, "its unknown endpoint is a node too")
	assert.Equal(t, "closing", g.channel(t, chTx2+":1").Status, "once, with the state of the pending list")
	assert.Equal(t, "active", g.channel(t, chTx1+":0").Status)
}

// case 4
func TestGraph_AnUnreadableNodeDoesNotHideTheOthers(t *testing.T) {
	h := testsupport.NewTestHarness()
	adminNetwork(h)
	locked := &testsupport.MockStateClient{}
	locked.On("GetState", mock.Anything, mock.Anything).Return(&lnrpc.GetStateResponse{State: lnrpc.WalletState_LOCKED}, nil).Maybe()
	h.GrpcFactory.StateByAddress = map[string]*testsupport.MockStateClient{lnd2Address: locked}

	rr := doPlain(h, http.MethodGet, graphPath, nil)

	g := readGraph(t, rr)
	assert.Equal(t, []string{"lnd-2"}, g.UnreadNodes)
	assert.Len(t, g.Nodes, 3, "the nodes of the gossip are still drawn")
	assert.Len(t, g.Channels, 3)
	assertBalances(t, g.channel(t, chTx1+":0"), 700000, 290000)
	assertBalances(t, g.channel(t, chTx2+":1"), 300000, 190000)
	assert.Empty(t, g.node(t, peerC).NodeID, "an unread node has no playground id")

	htmx := doHTMX(h, http.MethodGet, graphPath, nil)
	assert.Equal(t, http.StatusOK, htmx.Code)
	assert.Contains(t, htmx.Body.String(), "lnd-2", "the page names the node it could not read")
}

// case 4
func TestGraph_ANodeThatFailsIsUnreadAndDoesNotFailTheRequest(t *testing.T) {
	for _, method := range []string{"DescribeGraph", "ListChannels", "PendingChannels", "GetInfo"} {
		t.Run(method, func(t *testing.T) {
			h := testsupport.NewTestHarness()
			adminNetwork(h)
			broken := &testsupport.MockLightningClient{}
			installGraphNode(broken, peerB, "bob", graphGossip(), channelsOfB(), nodeOptions{failing: method})
			h.GrpcFactory.LightningByAddress[lnd1Address] = broken

			for _, rr := range []*httptest.ResponseRecorder{doPlain(h, http.MethodGet, graphPath, nil), doHTMX(h, http.MethodGet, graphPath, nil)} {
				assert.Equal(t, http.StatusOK, rr.Code)
				assert.NotContains(t, rr.Body.String(), "secret-detail", "the error of the node is not shown")
			}
			g := readGraph(t, doPlain(h, http.MethodGet, graphPath, nil))
			assert.Equal(t, []string{"lnd-1"}, g.UnreadNodes)
		})
	}
}

// case 5
func TestGraph_UserSeesTheGraphOfTheirNodeAndOnlyTheirBalances(t *testing.T) {
	h := testsupport.NewTestHarness()
	userNetwork(h)
	cookie := h.LoginAs(accountdomain.RoleUser, "lnd-1")

	g := readGraph(t, send(h, http.MethodGet, graphPath, nil, withCookies(cookie)))

	assert.Len(t, g.Nodes, 3, "the public graph as lnd-1 knows it")
	assert.Len(t, g.Channels, 3)
	ch1, ch2, ch3 := g.channel(t, chTx1+":0"), g.channel(t, chTx2+":1"), g.channel(t, chTx3+":2")
	assertBalances(t, ch1, 700000, 290000)
	assertBalances(t, ch2, 300000, 190000)
	assert.Nil(t, ch3.Balance1Sat, "the balances of a foreign channel are not known")
	assert.Nil(t, ch3.Balance2Sat)
	assert.EqualValues(t, 200000, ch3.CapacitySat, "its capacity is public")

	assert.Equal(t, "lnd-1", g.node(t, peerB).NodeID)
	assert.True(t, g.node(t, peerB).Self)
	for _, other := range []string{peerA, peerC} {
		assert.Empty(t, g.node(t, other).NodeID, "the id of another node is not shown")
		assert.False(t, g.node(t, other).Self)
	}
	raw := send(h, http.MethodGet, graphPath, nil, withCookies(cookie)).Body.String()
	for _, secret := range []string{"lnd-0", "lnd-2"} {
		assert.NotContains(t, raw, secret)
	}
	var generic map[string]any
	require.NoError(t, json.Unmarshal([]byte(raw), &generic))
	for _, c := range generic["channels"].([]any) {
		channel := c.(map[string]any)
		if channel["channelPoint"] == chTx3+":2" {
			assert.NotContains(t, channel, "balance1Sat", "an unknown balance has no field, a known 0 does")
			assert.NotContains(t, channel, "balance2Sat")
		}
	}

	for _, conn := range h.GrpcFactory.Opened() {
		assert.Equal(t, lnd1Address, conn.Address, "no connection to another node")
	}
}

// case 5: nothing in the request widens what a user reads.
func TestGraph_UserCannotAskForAnotherNode(t *testing.T) {
	for _, query := range []string{"?id=lnd-0", "?id=lnd-2&node=lnd-0", "?selected=lnd-0"} {
		t.Run(query, func(t *testing.T) {
			h := testsupport.NewTestHarness()
			userNetwork(h)
			cookie := h.LoginAs(accountdomain.RoleUser, "lnd-1")

			for kind, options := range clientKinds {
				rr := send(h, http.MethodGet, graphPath+query, nil, append(options, withCookies(cookie))...)
				assert.Equal(t, http.StatusOK, rr.Code, kind)
				assert.NotContains(t, rr.Body.String(), "lnd-0", kind)
				assert.NotContains(t, rr.Body.String(), "lnd-2", kind)
			}
			require.NotEmpty(t, h.GrpcFactory.Opened())
			for _, conn := range h.GrpcFactory.Opened() {
				assert.Equal(t, lnd1Address, conn.Address, "no connection to another node")
			}
		})
	}
}

// graphCalls records the RPCs of the graph and the connection each one was made on.
type graphCalls struct {
	mu    sync.Mutex
	calls []dataCall
}

func (g *graphCalls) record(h *testsupport.TestHarness, method string) {
	connection := lastConnection(h)
	g.mu.Lock()
	defer g.mu.Unlock()
	g.calls = append(g.calls, dataCall{method: method, connection: connection})
}

// case 6
func TestGraph_UserReadsWithTheirBakedMacaroonOnly(t *testing.T) {
	h := testsupport.NewTestHarness()
	recorder := &graphCalls{}
	bakery := userNetworkWith(h, nodeOptions{record: func(method string) { recorder.record(h, method) }})
	cookie := h.LoginAs(accountdomain.RoleUser, "lnd-1")

	rr := send(h, http.MethodGet, graphPath, nil, withCookies(cookie))

	require.Equal(t, http.StatusOK, rr.Code, rr.Body.String())
	baked := bakery.baked()
	require.Len(t, baked, 1)
	methods := map[string]bool{}
	for _, call := range recorder.calls {
		methods[call.method] = true
		assertUsesBaked(t, call.connection, baked[0], lnd1Address)
	}
	for _, want := range []string{"GetInfo", "DescribeGraph", "ListChannels"} {
		assert.True(t, methods[want], "%s is called with the baked macaroon", want)
	}
	assert.Len(t, connectionsWith(h, adminMacaroon), len(baked), "admin.macaroon only serves to bake")
	for _, p := range baked[0].permissions {
		entity, _, _ := strings.Cut(p, ":")
		assert.NotContains(t, []string{"macaroon", "signer", "uri"}, entity, "the baked rights stay the same: %v", baked[0].permissions)
	}
	assert.Contains(t, baked[0].permissions, "info:read")
}

// case 7
func TestGraph_UserWithoutANodeCallsNothing(t *testing.T) {
	for kind, options := range clientKinds {
		t.Run(kind, func(t *testing.T) {
			h := testsupport.NewTestHarness()
			userNetwork(h)
			cookie := h.LoginAs(accountdomain.RoleUser, "")

			rr := send(h, http.MethodGet, graphPath, nil, append(options, withCookies(cookie))...)

			assert.Equal(t, http.StatusOK, rr.Code)
			assert.Empty(t, h.GrpcFactory.Opened(), "no gRPC call")
			if kind == "plain" {
				g := readGraph(t, rr)
				assert.Empty(t, g.Nodes)
				assert.Empty(t, g.Channels)
			} else {
				assert.Contains(t, rr.Body.String(), "No node assigned")
			}
		})
	}
}

// case 8
func TestGraph_RequiresASession(t *testing.T) {
	h := testsupport.NewTestHarness()

	page := send(h, http.MethodGet, graphPage, nil)
	assertRedirect(t, page, loginPath, "the page without a session")

	for kind, options := range clientKinds {
		fragment := send(h, http.MethodGet, graphPath, nil, options...)
		assert.Equal(t, http.StatusUnauthorized, fragment.Code, kind)
	}
	assert.Empty(t, h.GrpcFactory.Opened())
}

// case 8: both are open to a user and to the admin, not admin-only.
func TestGraph_IsOpenToEveryAccount(t *testing.T) {
	h := testsupport.NewTestHarness()
	adminNetwork(h)
	userNetwork2 := h.LoginAs(accountdomain.RoleUser, "")

	for name, cookie := range map[string]*http.Cookie{"admin": h.AdminCookie(), "user": userNetwork2} {
		for _, path := range []string{graphPage, graphPath} {
			assert.Equal(t, http.StatusOK, send(h, http.MethodGet, path, nil, withCookies(cookie)).Code, "%s %s", name, path)
		}
	}
}

func saveLabel(t *testing.T, h *testsupport.TestHarness, pubKey, label string) {
	t.Helper()
	require.NoError(t, h.PeerLabels.Save(context.Background(), domain.PeerLabel{PubKey: domain.PeerPubKey(pubKey), Label: label}))
}

// case 9
func TestGraph_PeerLabelsAreShown(t *testing.T) {
	h := testsupport.NewTestHarness()
	adminNetwork(h)
	saveLabel(t, h, peerB, "Bob's shop")

	g := readGraph(t, doPlain(h, http.MethodGet, graphPath, nil))
	doc := parseHTML(t, doHTMX(h, http.MethodGet, graphPath, nil).Body.String())

	assert.Equal(t, "Bob's shop", g.node(t, peerB).Label)
	assert.Empty(t, g.node(t, peerA).Label)
	node := one(t, one(t, doc, withTag("svg"), "svg"), withValue("data-pubkey", peerB), "node B in the svg")
	assert.Contains(t, textOf(node), "Bob's shop")
	assert.Contains(t, textOf(one(t, doc, withTag("table"), "table")), "Bob's shop")
}

// anyAttribute tells whether an attribute of the tree contains the text.
func anyAttribute(root *html.Node, text string) bool {
	return len(elementsWhere(root, func(n *html.Node) bool {
		for _, a := range n.Attr {
			if strings.Contains(a.Val, text) {
				return true
			}
		}
		return false
	})) > 0
}

// case 9, security
func TestGraph_AliasesLabelsAndColorsCannotInjectMarkup(t *testing.T) {
	h := testsupport.NewTestHarness()
	gossip := graphGossip()
	gossip.Nodes[0].Alias = `<script>alert(1)</script>`
	gossip.Nodes[1].Color = "red;x"
	gossip.Nodes[2].Color = `#00ff00" onload="alert(2)`
	gossip.Nodes[2].Alias = `"><img src=x onerror=alert(3)>`
	adminNetworkOf(h, gossip)
	saveLabel(t, h, peerB, `<b onmouseover=alert(4)>Bob</b>`)

	body := doHTMX(h, http.MethodGet, graphPath, nil).Body.String()

	doc := parseHTML(t, body)
	for _, tag := range []string{"script", "img", "b"} {
		assert.Empty(t, elementsWhere(doc, withTag(tag)), "<%s> must not be created from a name", tag)
	}
	assert.False(t, anyAttribute(doc, "red;x"), "an invalid color is not echoed")
	assert.False(t, anyAttribute(doc, "onload"))
	assert.False(t, anyAttribute(doc, "onerror"))
	assert.False(t, anyAttribute(doc, "onmouseover"))
	for _, n := range elementsWhere(doc, func(n *html.Node) bool { return n.Type == html.ElementNode }) {
		for _, a := range n.Attr {
			assert.False(t, strings.HasPrefix(a.Key, "on"), "no event handler attribute: %s", a.Key)
		}
	}
	svg := one(t, doc, withTag("svg"), "svg")
	assert.Contains(t, textOf(svg), `<script>alert(1)</script>`, "the name is shown as text")
	assert.Contains(t, textOf(one(t, doc, withTag("table"), "table")), `<script>alert(1)</script>`)
	hexColor := regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
	for _, fill := range elementsWhere(svg, func(n *html.Node) bool { return n.Data == "circle" && valueOf(n, "fill") != "" }) {
		got := valueOf(fill, "fill")
		assert.True(t, hexColor.MatchString(got) || !strings.ContainsAny(got, ";\"'<> "), "fill %q is a color", got)
	}
}

// case 9: a valid color is drawn.
func TestGraph_ValidColorIsUsedForTheNode(t *testing.T) {
	h := testsupport.NewTestHarness()
	adminNetwork(h)

	doc := parseHTML(t, doHTMX(h, http.MethodGet, graphPath, nil).Body.String())

	node := one(t, doc, withValue("data-pubkey", peerA), "node A")
	circle := elementsWhere(node, withTag("circle"))
	require.NotEmpty(t, circle)
	assert.Equal(t, "#ff0000", valueOf(circle[0], "fill"))
}

// digits keeps the digits of a cell: "1 000 000 sats" and "1,000,000" both read 1000000.
func digits(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, s)
}

func rowOf(t *testing.T, doc *html.Node, point string) *html.Node {
	t.Helper()
	table := one(t, doc, withTag("table"), "table")
	return one(t, table, func(n *html.Node) bool { return n.Data == "tr" && valueOf(n, "data-channel-point") == point }, "row of "+point)
}

func cellDigits(row *html.Node) []string {
	var cells []string
	for _, td := range elementsWhere(row, withTag("td")) {
		cells = append(cells, digits(textOf(td)))
	}
	return cells
}

// case 10
func TestGraph_HTMLContractAndAccessibility(t *testing.T) {
	h := testsupport.NewTestHarness()
	userNetwork(h)
	cookie := h.LoginAs(accountdomain.RoleUser, "lnd-1")

	rr := send(h, http.MethodGet, graphPath, nil, withCookies(cookie), asHTMX())

	require.Equal(t, http.StatusOK, rr.Code)
	assert.Contains(t, rr.Header().Get("Content-Type"), "text/html")
	doc := parseHTML(t, rr.Body.String())

	// the picture has a name and a description
	svg := one(t, doc, withTag("svg"), "svg")
	assert.Equal(t, "img", valueOf(svg, "role"))
	labelled := strings.Fields(valueOf(svg, "aria-labelledby"))
	require.NotEmpty(t, labelled, "aria-labelledby")
	tags := map[string]bool{}
	for _, id := range labelled {
		target := one(t, svg, withID(id), "#"+id)
		tags[target.Data] = true
	}
	assert.True(t, tags["title"] && tags["desc"], "labelled by a title and a desc: %v", tags)

	// the same data in an accessible table
	table := one(t, doc, withTag("table"), "table")
	assert.NotEmpty(t, elementsWhere(table, withTag("caption")), "caption")
	headers := elementsWhere(table, withTag("th"))
	require.NotEmpty(t, headers)
	cols := 0
	for _, th := range headers {
		scope := valueOf(th, "scope")
		assert.Contains(t, []string{"col", "row"}, scope, "every header has a scope")
		if scope == "col" {
			cols++
		}
	}
	assert.Equal(t, 6, cols, "node 1, node 2, capacity, balance 1, balance 2, state")

	for _, point := range []string{chTx1 + ":0", chTx2 + ":1", chTx3 + ":2"} {
		row := rowOf(t, doc, point)
		assert.Equal(t, "active", valueOf(row, "data-status"), point)
		rowHeaders := 0
		for _, th := range elementsWhere(row, withTag("th")) {
			assert.Equal(t, "row", valueOf(th, "scope"))
			rowHeaders++
		}
		assert.GreaterOrEqual(t, rowHeaders, 1, "a row header for %s", point)

		drawn := elementsWhere(svg, withValue("data-channel-point", point))
		require.NotEmpty(t, drawn, "%s is drawn", point)
		for _, el := range drawn {
			assert.Equal(t, "active", valueOf(el, "data-status"), "state marker on the drawing of %s", point)
		}
	}

	// a channel of the user: capacity and both balances; a foreign one: "unknown"
	assert.Subset(t, cellDigits(rowOf(t, doc, chTx1+":0")), []string{"1000000", "700000", "290000"})
	foreign := rowOf(t, doc, chTx3+":2")
	assert.Contains(t, textOf(foreign), "unknown")
	assert.Contains(t, cellDigits(foreign), "200000")
	assert.NotContains(t, textOf(rowOf(t, doc, chTx1+":0")), "unknown")

	// "your node"
	own := one(t, svg, withValue("data-pubkey", peerB), "node B")
	assert.Equal(t, "true", valueOf(own, "data-self"))
	for _, other := range []string{peerA, peerC} {
		node := one(t, svg, withValue("data-pubkey", other), other)
		assert.NotEqual(t, "true", valueOf(node, "data-self"))
	}
}

// case 10: the state is a marker on the drawing and the row, whatever the state.
func TestGraph_EveryStateIsMarked(t *testing.T) {
	h := testsupport.NewTestHarness()
	adminNetwork(h)
	h.GrpcFactory.LightningByAddress[lnd0Address] = graphNodeMock(peerA, "alice", graphGossip(), []*lnrpc.Channel{
		{ChannelPoint: chTx1 + ":0", RemotePubkey: peerB, Capacity: 1000000, LocalBalance: 700000, RemoteBalance: 290000, Active: false},
	}, &lnrpc.PendingChannelsResponse{
		PendingOpenChannels: []*lnrpc.PendingChannelsResponse_PendingOpenChannel{{Channel: &lnrpc.PendingChannelsResponse_PendingChannel{
			RemoteNodePub: peerD, ChannelPoint: graphChTx4 + ":0", Capacity: 300000,
		}}},
		PendingForceClosingChannels: []*lnrpc.PendingChannelsResponse_ForceClosedChannel{{Channel: &lnrpc.PendingChannelsResponse_PendingChannel{
			RemoteNodePub: peerC, ChannelPoint: chTx3 + ":2", Capacity: 200000, LocalBalance: 100000, RemoteBalance: 90000,
		}}},
	})
	h.GrpcFactory.LightningByAddress[lnd1Address] = graphNodeMock(peerB, "bob", graphGossip(), channelsOfB()[1:], nil)
	h.GrpcFactory.LightningByAddress[lnd2Address] = graphNodeMock(peerC, "carol", graphGossip(), channelsOfC()[:1], nil)

	doc := parseHTML(t, doHTMX(h, http.MethodGet, graphPath, nil).Body.String())

	svg := one(t, doc, withTag("svg"), "svg")
	for point, status := range map[string]string{
		chTx1 + ":0":      "inactive",
		chTx3 + ":2":      "force_closing",
		graphChTx4 + ":0": "pending_open",
		chTx2 + ":1":      "active",
	} {
		assert.Equal(t, status, valueOf(rowOf(t, doc, point), "data-status"), "row of %s", point)
		drawn := elementsWhere(svg, withValue("data-channel-point", point))
		require.NotEmpty(t, drawn, point)
		for _, el := range drawn {
			assert.Equal(t, status, valueOf(el, "data-status"), "drawing of %s", point)
		}
	}
}

// case 11
func TestGraph_NothingReadableGivesAnEmptyGraphAndAMessage(t *testing.T) {
	h := testsupport.NewTestHarness()
	userNetworkWith(h, nodeOptions{failing: "DescribeGraph"})
	cookie := h.LoginAs(accountdomain.RoleUser, "lnd-1")

	g := readGraph(t, send(h, http.MethodGet, graphPath, nil, withCookies(cookie)))
	assert.Empty(t, g.Nodes)
	assert.Empty(t, g.Channels)
	assert.Equal(t, []string{"lnd-1"}, g.UnreadNodes)

	rr := send(h, http.MethodGet, graphPath, nil, withCookies(cookie), asHTMX())
	assert.Equal(t, http.StatusOK, rr.Code)
	assert.Contains(t, rr.Body.String(), "lnd-1", "the message names the node that could not be read")
	assert.NotContains(t, rr.Body.String(), "secret-detail")
	assert.NotContains(t, rr.Body.String(), "No node assigned")
}
