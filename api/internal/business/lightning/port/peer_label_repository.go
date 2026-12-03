package port

import (
	"context"

	"github.com/Lmare/lightning-playground/api/internal/business/lightning/domain"
)

// PeerLabelRepository is the outbound port storing the labels of the peers, shared by every user.
type PeerLabelRepository interface {
	FindAll(ctx context.Context) ([]domain.PeerLabel, error)
	// Save inserts the label of a peer or replaces it.
	Save(ctx context.Context, label domain.PeerLabel) error
	// Delete removes the label of a peer; an unknown peer is not an error.
	Delete(ctx context.Context, pubKey domain.PeerPubKey) error
}
