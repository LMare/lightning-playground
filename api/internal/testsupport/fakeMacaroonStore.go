package testsupport

import (
	"bytes"
	"context"
	"sync"

	"github.com/Lmare/lightning-playground/api/internal/business/lightning/domain"
	lnd "github.com/Lmare/lightning-playground/api/internal/infra/grpc/lnd"
)

// FakeMacaroonStore is an in-memory lnd.MacaroonStore with the rules of the real one: a credential
// is only created, or removed as stale, while its account owns the node.
type FakeMacaroonStore struct {
	mu          sync.Mutex
	accounts    *FakeAccountRepository
	credentials map[string]lnd.NodeCredential // by owner
	nextKey     uint64
	deleteErr   error
}

// NewFakeMacaroonStore builds an empty store reading the ownership of the nodes from accounts.
func NewFakeMacaroonStore(accounts *FakeAccountRepository) *FakeMacaroonStore {
	return &FakeMacaroonStore{accounts: accounts, credentials: map[string]lnd.NodeCredential{}, nextKey: 1000}
}

func copyCredential(c lnd.NodeCredential) lnd.NodeCredential {
	c.Macaroon = bytes.Clone(c.Macaroon)
	return c
}

func (s *FakeMacaroonStore) owns(ctx context.Context, ownerID string, node domain.NodeID) bool {
	account, err := s.accounts.FindByID(ctx, ownerID)
	return err == nil && account.NodeID == string(node)
}

func (s *FakeMacaroonStore) Reserve(ctx context.Context, ownerID string, node domain.NodeID) (lnd.NodeCredential, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if found, ok := s.credentials[ownerID]; ok {
		return copyCredential(found), nil
	}
	if !s.owns(ctx, ownerID, node) {
		return lnd.NodeCredential{}, domain.ErrNodeForbidden
	}
	created := lnd.NodeCredential{NodeID: node, RootKeyID: s.nextKey}
	s.nextKey++
	s.credentials[ownerID] = created
	return created, nil
}

func (s *FakeMacaroonStore) Save(_ context.Context, ownerID string, rootKeyID uint64, macaroon []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if found, ok := s.credentials[ownerID]; ok && found.RootKeyID == rootKeyID {
		found.Macaroon = bytes.Clone(macaroon)
		s.credentials[ownerID] = found
	}
	return nil
}

// FailDelete makes every following Delete fail with err and keep the credential; nil restores it.
func (s *FakeMacaroonStore) FailDelete(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.deleteErr = err
}

func (s *FakeMacaroonStore) Delete(_ context.Context, ownerID string) (lnd.NodeCredential, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.deleteErr != nil {
		return lnd.NodeCredential{}, false, s.deleteErr
	}
	found, ok := s.credentials[ownerID]
	delete(s.credentials, ownerID)
	return found, ok, nil
}

func (s *FakeMacaroonStore) DeleteStale(ctx context.Context, ownerID string, node domain.NodeID) (lnd.NodeCredential, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	found, ok := s.credentials[ownerID]
	if !ok || found.NodeID == node || !s.owns(ctx, ownerID, node) {
		return lnd.NodeCredential{}, false, nil
	}
	delete(s.credentials, ownerID)
	return found, true, nil
}

var _ lnd.MacaroonStore = (*FakeMacaroonStore)(nil)
