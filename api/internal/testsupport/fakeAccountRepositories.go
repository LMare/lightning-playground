package testsupport

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/Lmare/lightning-playground/api/internal/business/account/domain"
	"github.com/Lmare/lightning-playground/api/internal/business/account/port"
)

// FakeAccountRepository is an in-memory port.AccountRepository with the unique constraints of the
// real one.
type FakeAccountRepository struct {
	mu       sync.Mutex
	accounts []domain.Account // in creation order
	created  int
}

// NewFakeAccountRepository builds an empty repository.
func NewFakeAccountRepository() *FakeAccountRepository { return &FakeAccountRepository{} }

func copyAccount(a domain.Account) domain.Account {
	a.PasswordHash = bytes.Clone(a.PasswordHash)
	return a
}

// indexOf returns the position of the first matching account, -1 when none; the lock is held.
func (r *FakeAccountRepository) indexOf(match func(domain.Account) bool) int {
	return slices.IndexFunc(r.accounts, match)
}

func (r *FakeAccountRepository) nodeTaken(nodeID, exceptID string) bool {
	return nodeID != "" && r.indexOf(func(a domain.Account) bool { return a.NodeID == nodeID && a.ID != exceptID }) >= 0
}

func (r *FakeAccountRepository) emailTaken(email domain.Email, exceptID string) bool {
	return email != "" && r.indexOf(func(a domain.Account) bool { return a.Email == email && a.ID != exceptID }) >= 0
}

func (r *FakeAccountRepository) Create(_ context.Context, account domain.Account) (domain.Account, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.indexOf(func(a domain.Account) bool { return a.Username == account.Username }) >= 0 {
		return domain.Account{}, domain.ErrUsernameTaken
	}
	if r.nodeTaken(account.NodeID, "") {
		return domain.Account{}, domain.ErrNodeAlreadyAssigned
	}
	if r.emailTaken(account.Email, "") {
		return domain.Account{}, domain.ErrEmailTaken
	}
	if account.ID == "" {
		r.created++
		account.ID = fmt.Sprintf("account-%d", r.created)
	}
	r.accounts = append(r.accounts, copyAccount(account))
	return copyAccount(account), nil
}

func (r *FakeAccountRepository) find(match func(domain.Account) bool) (domain.Account, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	i := r.indexOf(match)
	if i < 0 {
		return domain.Account{}, domain.ErrAccountNotFound
	}
	return copyAccount(r.accounts[i]), nil
}

func (r *FakeAccountRepository) FindByUsername(_ context.Context, username domain.Username) (domain.Account, error) {
	return r.find(func(a domain.Account) bool { return a.Username == username })
}

func (r *FakeAccountRepository) FindByEmail(_ context.Context, email domain.Email) (domain.Account, error) {
	if email == "" {
		return domain.Account{}, domain.ErrAccountNotFound
	}
	return r.find(func(a domain.Account) bool { return a.Email == email })
}

func (r *FakeAccountRepository) UpdateEmail(_ context.Context, accountID string, email domain.Email) error {
	return r.update(accountID, func(a *domain.Account) error {
		if r.emailTaken(email, accountID) {
			return domain.ErrEmailTaken
		}
		a.Email = email
		return nil
	})
}

func (r *FakeAccountRepository) FindByID(_ context.Context, id string) (domain.Account, error) {
	return r.find(func(a domain.Account) bool { return a.ID == id })
}

func (r *FakeAccountRepository) FindAll(context.Context) ([]domain.Account, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	all := make([]domain.Account, 0, len(r.accounts))
	for _, a := range r.accounts {
		all = append(all, copyAccount(a))
	}
	return all, nil
}

// update changes the account of the id.
func (r *FakeAccountRepository) update(id string, change func(*domain.Account) error) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	i := r.indexOf(func(a domain.Account) bool { return a.ID == id })
	if i < 0 {
		return domain.ErrAccountNotFound
	}
	return change(&r.accounts[i])
}

func (r *FakeAccountRepository) AssignNode(_ context.Context, accountID, nodeID string) error {
	return r.update(accountID, func(a *domain.Account) error {
		if r.nodeTaken(nodeID, accountID) {
			return domain.ErrNodeAlreadyAssigned
		}
		a.NodeID = nodeID
		return nil
	})
}

func (r *FakeAccountRepository) UpdatePasswordHash(_ context.Context, accountID string, hash []byte) error {
	return r.update(accountID, func(a *domain.Account) error {
		a.PasswordHash = bytes.Clone(hash)
		return nil
	})
}

func (r *FakeAccountRepository) AdminExists(context.Context) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.indexOf(func(a domain.Account) bool { return a.Role == domain.RoleAdmin }) >= 0, nil
}

// FakeSessionRepository is an in-memory port.SessionRepository.
type FakeSessionRepository struct {
	mu       sync.Mutex
	sessions []domain.Session
}

// NewFakeSessionRepository builds an empty repository.
func NewFakeSessionRepository() *FakeSessionRepository { return &FakeSessionRepository{} }

func copySession(s domain.Session) domain.Session {
	s.TokenHash = bytes.Clone(s.TokenHash)
	return s
}

// All returns every stored session.
func (r *FakeSessionRepository) All() []domain.Session {
	r.mu.Lock()
	defer r.mu.Unlock()
	all := make([]domain.Session, 0, len(r.sessions))
	for _, s := range r.sessions {
		all = append(all, copySession(s))
	}
	return all
}

func (r *FakeSessionRepository) Create(_ context.Context, session domain.Session) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sessions = append(r.sessions, copySession(session))
	return nil
}

func (r *FakeSessionRepository) Find(_ context.Context, tokenHash []byte) (domain.Session, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, s := range r.sessions {
		if bytes.Equal(s.TokenHash, tokenHash) {
			return copySession(s), nil
		}
	}
	return domain.Session{}, domain.ErrSessionInvalid
}

func (r *FakeSessionRepository) Touch(_ context.Context, tokenHash []byte, lastSeenAt time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.sessions {
		if bytes.Equal(r.sessions[i].TokenHash, tokenHash) {
			r.sessions[i].LastSeenAt = lastSeenAt
		}
	}
	return nil
}

func (r *FakeSessionRepository) deleteWhere(match func(domain.Session) bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sessions = slices.DeleteFunc(r.sessions, match)
	return nil
}

func (r *FakeSessionRepository) Delete(_ context.Context, tokenHash []byte) error {
	return r.deleteWhere(func(s domain.Session) bool { return bytes.Equal(s.TokenHash, tokenHash) })
}

func (r *FakeSessionRepository) DeleteForAccount(_ context.Context, accountID string) error {
	return r.deleteWhere(func(s domain.Session) bool { return s.AccountID == accountID })
}

func (r *FakeSessionRepository) DeleteExpired(_ context.Context, now, idleSince time.Time) error {
	return r.deleteWhere(func(s domain.Session) bool {
		return !s.ExpiresAt.After(now) || !s.LastSeenAt.After(idleSince)
	})
}

// FakeSetupRepository is an in-memory port.SetupRepository honouring the setup singleton.
type FakeSetupRepository struct {
	mu       sync.Mutex
	accounts *FakeAccountRepository
	codes    []domain.SetupCode
	claimed  bool
}

// NewFakeSetupRepository builds a repository creating the admin in accounts.
func NewFakeSetupRepository(accounts *FakeAccountRepository) *FakeSetupRepository {
	return &FakeSetupRepository{accounts: accounts}
}

// Claim marks the setup as claimed without creating an account: another instance winning.
func (r *FakeSetupRepository) Claim() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.claimed = true
}

func (r *FakeSetupRepository) AddCode(_ context.Context, code domain.SetupCode) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	code.Hash = bytes.Clone(code.Hash)
	r.codes = append(r.codes, code)
	return nil
}

func (r *FakeSetupRepository) FindValidCode(_ context.Context, hash []byte, now time.Time) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.ContainsFunc(r.codes, func(c domain.SetupCode) bool {
		return bytes.Equal(c.Hash, hash) && c.IsValid(now)
	}), nil
}

func (r *FakeSetupRepository) CompleteSetup(ctx context.Context, admin domain.Account) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.claimed {
		return domain.ErrSetupDone
	}
	if _, err := r.accounts.Create(ctx, admin); err != nil {
		return err
	}
	r.claimed = true
	r.codes = nil
	return nil
}

var (
	_ port.AccountRepository = (*FakeAccountRepository)(nil)
	_ port.SessionRepository = (*FakeSessionRepository)(nil)
	_ port.SetupRepository   = (*FakeSetupRepository)(nil)
)
