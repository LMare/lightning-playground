package application

import (
	"context"
	"crypto/rand"
	"encoding/base32"
	"strings"
	"sync/atomic"
	"unicode"

	"github.com/Lmare/lightning-playground/api/internal/business/account/domain"
	"github.com/Lmare/lightning-playground/api/internal/business/account/port"
)

const (
	setupCodeBytes = 16
	// setupCodeGroup is the number of characters between two dashes of a printed code.
	setupCodeGroup = 4
)

// SetupService creates the first account, the admin, of a fresh install.
type SetupService struct {
	accounts port.AccountRepository
	setups   port.SetupRepository
	sessions port.SessionRepository
	hasher   port.PasswordHasher
	clock    port.Clock
	// done caches a positive IsDone: a setup is never undone, but another instance may do it.
	done atomic.Bool
}

// NewSetupService builds the first-run setup use cases.
func NewSetupService(accounts port.AccountRepository, setups port.SetupRepository, sessions port.SessionRepository, hasher port.PasswordHasher, clock port.Clock) *SetupService {
	return &SetupService{accounts: accounts, setups: setups, sessions: sessions, hasher: hasher, clock: clock}
}

// IsDone tells whether the admin exists.
func (s *SetupService) IsDone(ctx context.Context) (bool, error) {
	if s.done.Load() {
		return true, nil
	}
	exists, err := s.accounts.AdminExists(ctx)
	if err != nil {
		return false, err
	}
	if exists {
		s.done.Store(true)
	}
	return exists, nil
}

// IssueCode creates a new setup code, valid along with the ones issued before. Only its hash is
// stored: the returned value is the only copy.
func (s *SetupService) IssueCode(ctx context.Context) (string, error) {
	raw := make([]byte, setupCodeBytes)
	rand.Read(raw) // never returns an error
	code := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(raw)

	err := s.setups.AddCode(ctx, domain.SetupCode{
		Hash:      hashSecret(code),
		ExpiresAt: s.clock.Now().Add(domain.SetupCodeLifetime),
	})
	if err != nil {
		return "", err
	}
	return groupCode(code), nil
}

// groupCode splits a code with dashes, to make it easier to read and copy.
func groupCode(code string) string {
	var groups []string
	for len(code) > setupCodeGroup {
		groups = append(groups, code[:setupCodeGroup])
		code = code[setupCodeGroup:]
	}
	return strings.Join(append(groups, code), "-")
}

// normalizeCode undoes the grouping and tolerates lower case and spaces.
func normalizeCode(code string) string {
	return strings.ToUpper(strings.Map(func(r rune) rune {
		if r == '-' || unicode.IsSpace(r) {
			return -1
		}
		return r
	}, code))
}

// Complete creates the admin, owner of bootstrapNode, when the code is valid, and signs them in.
// It returns domain.ErrSetupDone when the setup was completed meanwhile.
func (s *SetupService) Complete(ctx context.Context, code, username, password, confirmation, bootstrapNode string) (string, domain.Principal, error) {
	// the code comes first: without it nothing else is looked at, and no password is hashed
	valid, err := s.setups.FindValidCode(ctx, hashSecret(normalizeCode(code)), s.clock.Now())
	if err != nil {
		return "", domain.Principal{}, err
	}
	if !valid {
		return "", domain.Principal{}, domain.ErrInvalidSetupCode
	}
	name, err := domain.ParseUsername(username)
	if err != nil {
		return "", domain.Principal{}, err
	}
	if err := domain.ValidateNewPassword([]byte(password), []byte(confirmation)); err != nil {
		return "", domain.Principal{}, err
	}
	hash, err := s.hasher.Hash([]byte(password))
	if err != nil {
		return "", domain.Principal{}, err
	}

	err = s.setups.CompleteSetup(ctx, domain.Account{
		Username:     name,
		Role:         domain.RoleAdmin,
		NodeID:       bootstrapNode,
		PasswordHash: hash,
		CreatedAt:    s.clock.Now(),
	})
	if err != nil {
		return "", domain.Principal{}, err
	}
	admin, err := s.accounts.FindByUsername(ctx, name)
	if err != nil {
		return "", domain.Principal{}, err
	}
	token, err := openSession(ctx, s.sessions, s.clock, admin.ID)
	if err != nil {
		return "", domain.Principal{}, err
	}
	return token, domain.PrincipalOf(admin), nil
}
