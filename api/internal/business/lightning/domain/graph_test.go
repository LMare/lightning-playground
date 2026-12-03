package domain_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/Lmare/lightning-playground/api/internal/business/lightning/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// channel-graph case 12: BuildChannelGraph, the merge of what the readable nodes know.

func graphKey(c string) domain.PeerPubKey { return domain.PeerPubKey("02" + strings.Repeat(c, 32)) }

func graphPoint(tx string, index uint32) domain.ChannelPoint {
	return domain.ChannelPoint{FundingTxID: strings.Repeat(tx, 32), OutputIndex: index}
}

var (
	keyA = graphKey("aa")
	keyB = graphKey("bb")
	keyC = graphKey("cc")
	keyD = graphKey("dd")
)

func nodeByKey(t *testing.T, g domain.ChannelGraph, key domain.PeerPubKey) domain.GraphNode {
	t.Helper()
	for _, n := range g.Nodes {
		if n.PubKey == key {
			return n
		}
	}
	require.FailNow(t, "node missing", "no node %s", key)
	return domain.GraphNode{}
}

func channelByPoint(t *testing.T, g domain.ChannelGraph, p domain.ChannelPoint) domain.GraphChannel {
	t.Helper()
	var found []domain.GraphChannel
	for _, c := range g.Channels {
		if c.Point == p {
			found = append(found, c)
		}
	}
	require.Len(t, found, 1, "channel %s must appear exactly once", p)
	return found[0]
}

// twoNodeViews: A and B are both read and both know the channel A-B (node1 A, node2 B).
func twoNodeViews() []domain.NodeView {
	graph := domain.NetworkGraph{
		Nodes: []domain.GraphNode{{PubKey: keyA, Alias: "alice", Color: "#ff0000"}, {PubKey: keyB, Alias: "bob", Color: "#00ff00"}},
		Channels: []domain.GraphChannel{
			{Point: graphPoint("11", 0), Node1: keyA, Node2: keyB, CapacitySat: 1000, Status: domain.ChannelActive},
		},
	}
	return []domain.NodeView{
		{ID: "lnd-0", Self: keyA, Graph: graph, Channels: []domain.Channel{
			{Point: graphPoint("11", 0), RemotePubKey: string(keyB), CapacitySat: 1000, LocalBalanceSat: 700, RemoteBalanceSat: 290, Status: domain.ChannelActive},
		}},
		{ID: "lnd-1", Self: keyB, Graph: graph, Channels: []domain.Channel{
			{Point: graphPoint("11", 0), RemotePubKey: string(keyA), CapacitySat: 1000, LocalBalanceSat: 290, RemoteBalanceSat: 700, Status: domain.ChannelActive},
		}},
	}
}

func TestBuildChannelGraph_DeduplicatesNodesAndChannels(t *testing.T) {
	got := domain.BuildChannelGraph(twoNodeViews(), nil, nil)

	assert.Len(t, got.Nodes, 2)
	assert.Len(t, got.Channels, 1)
	assert.ElementsMatch(t, []domain.PeerPubKey{keyA, keyB}, got.Self)
	assert.Equal(t, domain.NodeID("lnd-0"), nodeByKey(t, got, keyA).NodeID)
	assert.Equal(t, domain.NodeID("lnd-1"), nodeByKey(t, got, keyB).NodeID)
	assert.Equal(t, "alice", nodeByKey(t, got, keyA).Alias)
}

func TestBuildChannelGraph_OnlyTheNodesReadGetAPlaygroundID(t *testing.T) {
	views := twoNodeViews()[:1] // only A is read; B is known from the gossip

	got := domain.BuildChannelGraph(views, nil, nil)

	assert.Equal(t, domain.NodeID("lnd-0"), nodeByKey(t, got, keyA).NodeID)
	assert.Equal(t, domain.NodeID(""), nodeByKey(t, got, keyB).NodeID)
	assert.Equal(t, []domain.PeerPubKey{keyA}, got.Self)
}

func TestBuildChannelGraph_BalancesAreOrientedToNode1AndNode2(t *testing.T) {
	// read by node1, then by node2 only
	for name, views := range map[string][]domain.NodeView{
		"reader is node1": twoNodeViews()[:1],
		"reader is node2": twoNodeViews()[1:],
		"both readers":    twoNodeViews(),
	} {
		t.Run(name, func(t *testing.T) {
			got := domain.BuildChannelGraph(views, nil, nil)

			c := channelByPoint(t, got, graphPoint("11", 0))
			assert.Equal(t, keyA, c.Node1)
			assert.Equal(t, keyB, c.Node2)
			assert.True(t, c.BalanceKnown)
			assert.EqualValues(t, 700, c.Balance1Sat, "balance on node1's side")
			assert.EqualValues(t, 290, c.Balance2Sat, "balance on node2's side")
		})
	}
}

func TestBuildChannelGraph_NoBalanceWhenNoEndpointWasRead(t *testing.T) {
	// C reads the graph, but the channel A-B is not one of its own
	views := []domain.NodeView{{ID: "lnd-2", Self: keyC, Graph: domain.NetworkGraph{
		Nodes:    []domain.GraphNode{{PubKey: keyA}, {PubKey: keyB}, {PubKey: keyC}},
		Channels: []domain.GraphChannel{{Point: graphPoint("11", 0), Node1: keyA, Node2: keyB, CapacitySat: 1000, Status: domain.ChannelActive}},
	}}}

	got := domain.BuildChannelGraph(views, nil, nil)

	c := channelByPoint(t, got, graphPoint("11", 0))
	assert.False(t, c.BalanceKnown)
	assert.EqualValues(t, 1000, c.CapacitySat)
}

func TestBuildChannelGraph_ListChannelsStatusOverridesTheGraphStatus(t *testing.T) {
	views := twoNodeViews()[:1]
	views[0].Channels[0].Status = domain.ChannelClosing

	got := domain.BuildChannelGraph(views, nil, nil)

	assert.Equal(t, domain.ChannelClosing, channelByPoint(t, got, graphPoint("11", 0)).Status)
}

func TestBuildChannelGraph_PendingChannelIsAddedWithItsUnknownEndpoint(t *testing.T) {
	views := []domain.NodeView{{ID: "lnd-0", Self: keyA,
		Graph: domain.NetworkGraph{Nodes: []domain.GraphNode{{PubKey: keyA, Alias: "alice"}}},
		Channels: []domain.Channel{
			{Point: graphPoint("22", 1), RemotePubKey: string(keyD), CapacitySat: 300, LocalBalanceSat: 200, RemoteBalanceSat: 90, Status: domain.ChannelPendingOpen},
		}}}

	got := domain.BuildChannelGraph(views, nil, nil)

	c := channelByPoint(t, got, graphPoint("22", 1))
	assert.Equal(t, domain.ChannelPendingOpen, c.Status)
	assert.ElementsMatch(t, []domain.PeerPubKey{keyA, keyD}, []domain.PeerPubKey{c.Node1, c.Node2})
	assert.True(t, c.BalanceKnown)
	local, remote := c.Balance1Sat, c.Balance2Sat
	if c.Node1 == keyD {
		local, remote = remote, local
	}
	assert.EqualValues(t, 200, local)
	assert.EqualValues(t, 90, remote)
	d := nodeByKey(t, got, keyD)
	assert.Empty(t, d.Alias, "only its pubkey is known")
	assert.Equal(t, domain.NodeID(""), d.NodeID)
}

func TestBuildChannelGraph_AppliesLabelsByPubKey(t *testing.T) {
	got := domain.BuildChannelGraph(twoNodeViews(), map[domain.PeerPubKey]string{keyB: "Bob's shop", keyD: "unused"}, nil)

	assert.Equal(t, "Bob's shop", nodeByKey(t, got, keyB).Label)
	assert.Empty(t, nodeByKey(t, got, keyA).Label)
	assert.Len(t, got.Nodes, 2, "a label of an unknown node does not add a node")
}

func TestBuildChannelGraph_KeepsTheUnreadNodes(t *testing.T) {
	got := domain.BuildChannelGraph(nil, nil, []domain.NodeID{"lnd-2"})

	assert.Equal(t, []domain.NodeID{"lnd-2"}, got.Unread)
	assert.Empty(t, got.Nodes)
	assert.Empty(t, got.Channels)
}

func TestBuildChannelGraph_OrderIsDeterministic(t *testing.T) {
	views := twoNodeViews()
	views[0].Graph.Nodes = append(slices.Clone(views[0].Graph.Nodes), domain.GraphNode{PubKey: keyC, Alias: "carol"})
	views[0].Graph.Channels = append(slices.Clone(views[0].Graph.Channels),
		domain.GraphChannel{Point: graphPoint("00", 5), Node1: keyB, Node2: keyC, CapacitySat: 5, Status: domain.ChannelActive},
		domain.GraphChannel{Point: graphPoint("ff", 0), Node1: keyA, Node2: keyC, CapacitySat: 6, Status: domain.ChannelActive})
	reversed := []domain.NodeView{views[1], views[0]}
	labels := map[domain.PeerPubKey]string{keyC: "Aaron"} // the label sorts before every alias

	got := domain.BuildChannelGraph(views, labels, nil)
	again := domain.BuildChannelGraph(reversed, labels, nil)

	assert.Equal(t, got.Nodes, again.Nodes)
	assert.Equal(t, got.Channels, again.Channels)
	// nodes by display name (label, alias, pubkey): the label "Aaron", then alice, bob
	var order []domain.PeerPubKey
	for _, n := range got.Nodes {
		order = append(order, n.PubKey)
	}
	assert.Equal(t, []domain.PeerPubKey{keyC, keyA, keyB}, order)
	// channels by channel point
	var points []string
	for _, c := range got.Channels {
		points = append(points, c.Point.String())
	}
	assert.True(t, slices.IsSorted(points), "channels sorted by channel point: %v", points)
}
