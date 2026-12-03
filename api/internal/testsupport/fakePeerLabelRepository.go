package testsupport

import (
	"context"
	"sync"

	"github.com/Lmare/lightning-playground/api/internal/business/lightning/domain"
	"github.com/Lmare/lightning-playground/api/internal/business/lightning/port"
)

// FakePeerLabelRepository is an in-memory port.PeerLabelRepository.
type FakePeerLabelRepository struct {
	mu     sync.Mutex
	labels map[domain.PeerPubKey]string
}

var _ port.PeerLabelRepository = (*FakePeerLabelRepository)(nil)

// NewFakePeerLabelRepository builds an empty repository.
func NewFakePeerLabelRepository() *FakePeerLabelRepository {
	return &FakePeerLabelRepository{labels: map[domain.PeerPubKey]string{}}
}

func (r *FakePeerLabelRepository) FindAll(context.Context) ([]domain.PeerLabel, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	all := make([]domain.PeerLabel, 0, len(r.labels))
	for pubKey, label := range r.labels {
		all = append(all, domain.PeerLabel{PubKey: pubKey, Label: label})
	}
	return all, nil
}

func (r *FakePeerLabelRepository) Save(_ context.Context, label domain.PeerLabel) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.labels[label.PubKey] = label.Label
	return nil
}

func (r *FakePeerLabelRepository) Delete(_ context.Context, pubKey domain.PeerPubKey) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.labels, pubKey)
	return nil
}
