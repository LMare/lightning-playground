package application

import (
	"context"
	"log"

	"github.com/Lmare/lightning-playground/api/internal/business/lightning/domain"
	"github.com/Lmare/lightning-playground/api/internal/business/lightning/port"
)

// GraphService is the use case of the channel graph.
type GraphService struct {
	repo      port.NodeRepository
	inspector port.NodeInspector
	channels  port.ChannelGateway
	graph     port.GraphGateway
	labels    port.PeerLabelRepository
}

// NewGraphService builds the channel graph use case. labels may be nil.
func NewGraphService(repo port.NodeRepository, inspector port.NodeInspector, channels port.ChannelGateway, graph port.GraphGateway, labels port.PeerLabelRepository) *GraphService {
	return &GraphService{repo: repo, inspector: inspector, channels: channels, graph: graph, labels: labels}
}

// ChannelGraph reads every node the viewer may access, in id order, and merges what they know. A
// node that cannot be read (locked, unreachable, failing) is listed as unread and does not fail
// the request: nothing readable gives an empty graph.
func (s *GraphService) ChannelGraph(ctx context.Context, viewer domain.Viewer) (domain.ChannelGraph, error) {
	ids, err := s.repo.GetNodesIds()
	if err != nil {
		return domain.ChannelGraph{}, err
	}

	var views []domain.NodeView
	var unread []domain.NodeID
	for _, raw := range ids {
		id, err := domain.ParseNodeID(raw)
		if err != nil {
			log.Printf("[WARN] ignoring node %q: %v", raw, err)
			continue
		}
		if !viewer.CanAccess(id) {
			continue
		}
		view, err := s.readNode(ctx, id)
		if err != nil {
			log.Printf("[WARN] graph: node %q not read: %v", id, err)
			unread = append(unread, id)
			continue
		}
		views = append(views, view)
	}

	return domain.BuildChannelGraph(views, s.peerLabels(ctx), unread), nil
}

// readNode reads what one ready node knows; any failure means the node is unread.
func (s *GraphService) readNode(ctx context.Context, id domain.NodeID) (domain.NodeView, error) {
	state, err := s.inspector.GetWalletState(ctx, id)
	if err != nil {
		return domain.NodeView{}, err
	}
	if !state.IsReady() {
		return domain.NodeView{}, domain.ErrWalletNotReady
	}
	info, err := s.inspector.GetInfo(ctx, id)
	if err != nil {
		return domain.NodeView{}, err
	}
	if info.PubKey == "" {
		return domain.NodeView{}, domain.ErrInvalidPeerPubKey
	}
	network, err := s.graph.DescribeGraph(ctx, id)
	if err != nil {
		return domain.NodeView{}, err
	}
	channels, err := s.channels.ListChannels(ctx, id)
	if err != nil {
		return domain.NodeView{}, err
	}
	return domain.NodeView{ID: id, Self: info.PubKey, Graph: network, Channels: channels}, nil
}

// peerLabels returns the labels by public key; they only decorate the graph, so a failure is
// logged and the graph is shown without them.
func (s *GraphService) peerLabels(ctx context.Context) map[domain.PeerPubKey]string {
	if s.labels == nil {
		return nil
	}
	labels, err := s.labels.FindAll(ctx)
	if err != nil {
		log.Printf("[ERROR] reading the peer labels: %v", err)
		return nil
	}
	byKey := make(map[domain.PeerPubKey]string, len(labels))
	for _, l := range labels {
		byKey[l.PubKey] = l.Label
	}
	return byKey
}
