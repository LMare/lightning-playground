package testsupport

import (
	"bytes"
	"context"
	"slices"
	"sync"
	"time"

	"github.com/Lmare/lightning-playground/api/internal/business/account/domain"
	"github.com/Lmare/lightning-playground/api/internal/business/account/port"
)

// FakeTokenRepo is an in-memory port.TokenRepository: single use, expiry judged at the time given,
// a new token revoking the previous unused one of the same account and purpose.
type FakeTokenRepo struct {
	mu     sync.Mutex
	tokens []domain.Token
}

var _ port.TokenRepository = (*FakeTokenRepo)(nil)

// NewFakeTokenRepo builds an empty repository.
func NewFakeTokenRepo() *FakeTokenRepo { return &FakeTokenRepo{} }

func copyToken(t domain.Token) domain.Token {
	t.Hash = bytes.Clone(t.Hash)
	return t
}

// All returns copies of every stored token.
func (r *FakeTokenRepo) All() []domain.Token {
	r.mu.Lock()
	defer r.mu.Unlock()
	all := make([]domain.Token, 0, len(r.tokens))
	for _, t := range r.tokens {
		all = append(all, copyToken(t))
	}
	return all
}

func (r *FakeTokenRepo) Create(_ context.Context, token domain.Token) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.tokens = slices.DeleteFunc(r.tokens, func(t domain.Token) bool {
		return t.AccountID == token.AccountID && t.Purpose == token.Purpose && t.UsedAt.IsZero()
	})
	r.tokens = append(r.tokens, copyToken(token))
	return nil
}

// valid returns the position of the usable token with this hash, -1 when none; the lock is held.
func (r *FakeTokenRepo) valid(hash []byte, now time.Time) int {
	return slices.IndexFunc(r.tokens, func(t domain.Token) bool {
		return bytes.Equal(t.Hash, hash) && t.UsedAt.IsZero() && t.ExpiresAt.After(now)
	})
}

func (r *FakeTokenRepo) Find(_ context.Context, hash []byte, now time.Time) (domain.Token, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	i := r.valid(hash, now)
	if i < 0 {
		return domain.Token{}, domain.ErrInvalidToken
	}
	return copyToken(r.tokens[i]), nil
}

func (r *FakeTokenRepo) Consume(_ context.Context, hash []byte, now time.Time) (domain.Token, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	i := r.valid(hash, now)
	if i < 0 {
		return domain.Token{}, domain.ErrInvalidToken
	}
	r.tokens[i].UsedAt = now
	return copyToken(r.tokens[i]), nil
}
