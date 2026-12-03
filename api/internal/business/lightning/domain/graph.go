package domain

import (
	"slices"
	"strings"
)

// GraphNode is a node of the channel graph.
type GraphNode struct {
	PubKey PeerPubKey
	Alias  string
	// Color is "#rrggbb" as announced by the node; the view validates it, not the domain.
	Color string
	// Label is the peer label, "" when there is none.
	Label string
	// NodeID is the playground node, "" unless the viewer read this node.
	NodeID NodeID
}

// DisplayName is what names the node: its label, else its alias, else its public key.
func (n GraphNode) DisplayName() string {
	switch {
	case n.Label != "":
		return n.Label
	case n.Alias != "":
		return n.Alias
	default:
		return string(n.PubKey)
	}
}

// GraphChannel is a channel between Node1 and Node2.
type GraphChannel struct {
	Point        ChannelPoint
	Node1, Node2 PeerPubKey
	CapacitySat  int64
	Status       ChannelStatus
	// BalanceKnown is true when one endpoint of the channel was read.
	BalanceKnown bool
	// Balance1Sat is the balance on the side of Node1, Balance2Sat on the side of Node2.
	Balance1Sat int64
	Balance2Sat int64
}

// NetworkGraph is the graph as one node knows it. Its channels carry no balance.
type NetworkGraph struct {
	Nodes    []GraphNode
	Channels []GraphChannel
}

// NodeView is what was read from one accessible node.
type NodeView struct {
	ID       NodeID
	Self     PeerPubKey
	Graph    NetworkGraph
	Channels []Channel
}

// ChannelGraph is the merged graph shown to the viewer.
type ChannelGraph struct {
	Nodes    []GraphNode
	Channels []GraphChannel
	// Self holds the nodes read for the viewer ("your node").
	Self []PeerPubKey
	// Unread holds the accessible nodes that could not be read (locked, unreachable).
	Unread []NodeID
}

// BuildChannelGraph merges the views of the readable nodes into one graph. labels is keyed by
// public key. Nodes and channels appear once. A channel listed by a node gets its balances, its
// state and, when no graph knows it (pending, private), an entry of its own. The output is sorted:
// nodes by display name, channels by channel point.
func BuildChannelGraph(views []NodeView, labels map[PeerPubKey]string, unread []NodeID) ChannelGraph {
	// the order of the views must not change the result
	views = slices.Clone(views)
	slices.SortStableFunc(views, func(a, b NodeView) int { return strings.Compare(string(a.ID), string(b.ID)) })

	nodes := map[PeerPubKey]*GraphNode{}
	node := func(key PeerPubKey) *GraphNode {
		n, ok := nodes[key]
		if !ok {
			n = &GraphNode{PubKey: key}
			nodes[key] = n
		}
		return n
	}
	channels := map[ChannelPoint]*GraphChannel{}
	var order []ChannelPoint
	var self []PeerPubKey

	for _, view := range views {
		for _, gn := range view.Graph.Nodes {
			n := node(gn.PubKey)
			if n.Alias == "" {
				n.Alias = gn.Alias
			}
			if n.Color == "" {
				n.Color = gn.Color
			}
		}
		for _, gc := range view.Graph.Channels {
			if _, known := channels[gc.Point]; known {
				continue
			}
			c := gc
			c.BalanceKnown, c.Balance1Sat, c.Balance2Sat = false, 0, 0
			channels[c.Point] = &c
			order = append(order, c.Point)
			node(c.Node1)
			node(c.Node2)
		}
		if view.Self != "" {
			node(view.Self).NodeID = view.ID
			self = append(self, view.Self)
		}
	}

	for _, view := range views {
		if view.Self == "" {
			continue
		}
		for _, lc := range view.Channels {
			remote, err := ParsePeerPubKey(lc.RemotePubKey)
			if err != nil {
				continue
			}
			c, known := channels[lc.Point]
			if !known {
				c = &GraphChannel{Point: lc.Point, Node1: view.Self, Node2: remote, CapacitySat: lc.CapacitySat}
				channels[lc.Point] = c
				order = append(order, lc.Point)
				node(view.Self)
				node(remote)
			}
			switch view.Self {
			case c.Node1:
				c.Balance1Sat, c.Balance2Sat = lc.LocalBalanceSat, lc.RemoteBalanceSat
			case c.Node2:
				c.Balance1Sat, c.Balance2Sat = lc.RemoteBalanceSat, lc.LocalBalanceSat
			default:
				// this node is not an endpoint of the channel the gossip describes: trust the gossip
				continue
			}
			c.BalanceKnown = true
			c.Status = lc.Status
		}
	}

	out := ChannelGraph{Self: self, Unread: unread}
	for key, n := range nodes {
		n.Label = labels[key]
		out.Nodes = append(out.Nodes, *n)
	}
	slices.SortFunc(out.Nodes, compareNodes)
	for _, point := range order {
		out.Channels = append(out.Channels, *channels[point])
	}
	slices.SortFunc(out.Channels, func(a, b GraphChannel) int {
		return strings.Compare(a.Point.String(), b.Point.String())
	})
	return out
}

func compareNodes(a, b GraphNode) int {
	na, nb := a.DisplayName(), b.DisplayName()
	if c := strings.Compare(strings.ToLower(na), strings.ToLower(nb)); c != 0 {
		return c
	}
	if c := strings.Compare(na, nb); c != 0 {
		return c
	}
	return strings.Compare(string(a.PubKey), string(b.PubKey))
}
