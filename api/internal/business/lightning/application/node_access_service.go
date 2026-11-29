package application

import (
	"context"

	"github.com/Lmare/lightning-playground/api/internal/business/lightning/port"
)

// NodeAccessService is the use case set about the access of the users to the nodes.
type NodeAccessService struct {
	revoker port.NodeAccessRevoker
}

// NewNodeAccessService builds the node access use cases.
func NewNodeAccessService(revoker port.NodeAccessRevoker) *NodeAccessService {
	return &NodeAccessService{revoker: revoker}
}

// Revoke withdraws the access the owner was given to a node, to call once their node is taken away
// or changed.
func (s *NodeAccessService) Revoke(ctx context.Context, ownerID string) error {
	return s.revoker.RevokeAccess(ctx, ownerID)
}
