package lnd_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	lnrpc "github.com/Lmare/lightning-playground/api/gRPC/github.com/lightningnetwork/lnd/lnrpc"
	"github.com/Lmare/lightning-playground/api/internal/business/lightning/domain"
	"github.com/Lmare/lightning-playground/api/internal/business/lightning/port"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

// channel-graph case 13: Gateway.DescribeGraph.

func gk(c string) string { return "02" + strings.Repeat(c, 32) }

func TestDescribeGraph_Mapping(t *testing.T) {
	gw, factory := newGateway()
	var _ port.GraphGateway = gw
	factory.Lightning.On("DescribeGraph", mock.Anything, mock.Anything).Return(&lnrpc.ChannelGraph{
		Nodes: []*lnrpc.LightningNode{
			{PubKey: gk("aa"), Alias: "alice", Color: "#112233"},
			{PubKey: gk("bb"), Alias: "bob", Color: "red;x"}, // validated by the view, not here
		},
		Edges: []*lnrpc.ChannelEdge{
			{ChanPoint: tx1 + ":0", Node1Pub: gk("aa"), Node2Pub: gk("bb"), Capacity: 1000,
				Node1Policy: &lnrpc.RoutingPolicy{}, Node2Policy: &lnrpc.RoutingPolicy{}},
			{ChanPoint: tx2 + ":1", Node1Pub: gk("bb"), Node2Pub: gk("aa"), Capacity: 2000,
				Node1Policy: &lnrpc.RoutingPolicy{Disabled: true}},
			{ChanPoint: tx3 + ":2", Node1Pub: gk("aa"), Node2Pub: gk("bb"), Capacity: 3000}, // no policy yet
		},
	}, nil)

	got, err := gw.DescribeGraph(context.Background(), "lnd-0")

	require.NoError(t, err)
	assert.Equal(t, []domain.GraphNode{
		{PubKey: domain.PeerPubKey(gk("aa")), Alias: "alice", Color: "#112233"},
		{PubKey: domain.PeerPubKey(gk("bb")), Alias: "bob", Color: "red;x"},
	}, got.Nodes)
	require.Len(t, got.Channels, 3)
	assert.Equal(t, domain.GraphChannel{
		Point: domain.ChannelPoint{FundingTxID: tx1, OutputIndex: 0}, Node1: domain.PeerPubKey(gk("aa")), Node2: domain.PeerPubKey(gk("bb")),
		CapacitySat: 1000, Status: domain.ChannelActive,
	}, got.Channels[0])
	assert.Equal(t, domain.ChannelInactive, got.Channels[1].Status, "a disabled policy makes the channel inactive")
	assert.EqualValues(t, 2000, got.Channels[1].CapacitySat)
	assert.Equal(t, domain.ChannelActive, got.Channels[2].Status)
	for _, c := range got.Channels {
		assert.False(t, c.BalanceKnown, "the graph carries no balance")
	}
	assert.Equal(t, "lnd-0.lnd.test:10009", factory.Connections[0].Address)
}

func TestDescribeGraph_AsksForTheUnannouncedChannels(t *testing.T) {
	gw, factory := newGateway()
	factory.Lightning.On("DescribeGraph", mock.Anything, mock.MatchedBy(func(r *lnrpc.ChannelGraphRequest) bool {
		return r.GetIncludeUnannounced()
	})).Return(&lnrpc.ChannelGraph{}, nil)

	_, err := gw.DescribeGraph(context.Background(), "lnd-0")

	assert.NoError(t, err)
	factory.Lightning.AssertExpectations(t)
}

func TestDescribeGraph_SkipsInvalidEntries(t *testing.T) {
	gw, factory := newGateway()
	factory.Lightning.On("DescribeGraph", mock.Anything, mock.Anything).Return(&lnrpc.ChannelGraph{
		Nodes: []*lnrpc.LightningNode{{PubKey: "not-a-key", Alias: "bad"}, {PubKey: gk("aa"), Alias: "alice"}},
		Edges: []*lnrpc.ChannelEdge{
			{ChanPoint: "bad", Node1Pub: gk("aa"), Node2Pub: gk("bb"), Capacity: 1},
			{ChanPoint: tx1 + ":0", Node1Pub: "zz", Node2Pub: gk("bb"), Capacity: 1},
			{ChanPoint: tx2 + ":0", Node1Pub: gk("aa"), Node2Pub: gk("bb"), Capacity: 5},
		},
	}, nil)

	got, err := gw.DescribeGraph(context.Background(), "lnd-0")

	require.NoError(t, err)
	require.Len(t, got.Channels, 1)
	assert.EqualValues(t, 5, got.Channels[0].CapacitySat)
	require.Len(t, got.Nodes, 1)
	assert.Equal(t, "alice", got.Nodes[0].Alias)
}

func TestDescribeGraph_Failures(t *testing.T) {
	boom := errors.New("boom")

	gw, f := newGateway()
	f.Lightning.On("DescribeGraph", mock.Anything, mock.Anything).Return(nil, boom)
	_, err := gw.DescribeGraph(context.Background(), "lnd-0")
	assert.ErrorIs(t, err, boom)

	gw, f = newGateway()
	f.Err = boom
	_, err = gw.DescribeGraph(context.Background(), "lnd-0")
	assert.ErrorIs(t, err, boom)
}

func TestGetInfo_MapsTheIdentityPubKey(t *testing.T) {
	gw, factory := newGateway()
	factory.Lightning.On("GetInfo", mock.Anything, mock.Anything).Return(&lnrpc.GetInfoResponse{IdentityPubkey: gk("aa")}, nil)

	info, err := gw.GetInfo(context.Background(), "lnd-0")

	require.NoError(t, err)
	assert.Equal(t, domain.PeerPubKey(gk("aa")), info.PubKey)
}
