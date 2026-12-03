// Package fixednodes is the node provisioner of platforms whose nodes are fixed (docker compose,
// local runs): no node can be added.
package fixednodes

import (
	"context"

	"github.com/Lmare/lightning-playground/api/internal/business/account/domain"
	"github.com/Lmare/lightning-playground/api/internal/business/account/port"
)

// NodeProvisioner answers domain.ErrProvisioningUnsupported to everything.
type NodeProvisioner struct{}

var _ port.NodeProvisioner = NodeProvisioner{}

// NewNodeProvisioner builds the provisioner of a platform with fixed nodes.
func NewNodeProvisioner() NodeProvisioner { return NodeProvisioner{} }

func (NodeProvisioner) Requested(context.Context) ([]string, error) {
	return nil, domain.ErrProvisioningUnsupported
}

func (NodeProvisioner) AddNode(context.Context, int) (string, error) {
	return "", domain.ErrProvisioningUnsupported
}
