package application

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"strings"
	"time"

	"github.com/Lmare/lightning-playground/api/internal/business/account/domain"
	"github.com/Lmare/lightning-playground/api/internal/business/account/port"
)

// issueToken stores a new one-time token of the account, which revokes the unused ones of the same
// purpose, and returns its secret: only the hash is stored.
func issueToken(ctx context.Context, tokens port.TokenRepository, clock port.Clock, accountID string, purpose domain.TokenPurpose, ttl time.Duration) (string, error) {
	raw := make([]byte, 32)
	rand.Read(raw) // never returns an error
	secret := hex.EncodeToString(raw)
	now := clock.Now()
	err := tokens.Create(ctx, domain.Token{
		Hash:      hashSecret(secret),
		AccountID: accountID,
		Purpose:   purpose,
		ExpiresAt: now.Add(ttl),
		CreatedAt: now,
	})
	if err != nil {
		return "", err
	}
	return secret, nil
}

// setPasswordLink is the address mailed to the user: built from the configured base URL, never
// from a request.
func setPasswordLink(baseURL, token string) string {
	return strings.TrimRight(baseURL, "/") + "/set-password?token=" + token
}

// PasswordResetService lets the owner of a one-time link (invitation or reset) choose a password.
type PasswordResetService struct {
	accounts port.AccountRepository
	tokens   port.TokenRepository
	sessions port.SessionRepository
	hasher   port.PasswordHasher
	clock    port.Clock
}

// NewPasswordResetService builds the use cases of the one-time links.
func NewPasswordResetService(accounts port.AccountRepository, tokens port.TokenRepository, sessions port.SessionRepository, hasher port.PasswordHasher, clock port.Clock) *PasswordResetService {
	return &PasswordResetService{accounts: accounts, tokens: tokens, sessions: sessions, hasher: hasher, clock: clock}
}

// CheckToken tells whether the link is still valid (domain.ErrInvalidToken otherwise). It does
// not use it.
func (s *PasswordResetService) CheckToken(ctx context.Context, token string) error {
	_, err := s.tokens.Find(ctx, hashSecret(token), s.clock.Now())
	return err
}

// SetPassword sets the password of the account the link belongs to, and ends every session of that
// account. No session is opened: the user signs in afterwards. The password is checked before the
// link is used, so a typo does not burn it; a bad password with an invalid link is
// domain.ErrInvalidToken.
func (s *PasswordResetService) SetPassword(ctx context.Context, token, password, confirmation string) error {
	if err := domain.ValidateNewPassword([]byte(password), []byte(confirmation)); err != nil {
		if checkErr := s.CheckToken(ctx, token); checkErr != nil {
			return checkErr
		}
		return err
	}
	used, err := s.tokens.Consume(ctx, hashSecret(token), s.clock.Now())
	if err != nil {
		return err
	}
	hash, err := s.hasher.Hash([]byte(password))
	if err != nil {
		return err
	}
	if err := s.accounts.UpdatePasswordHash(ctx, used.AccountID, hash); err != nil {
		return err
	}
	return s.sessions.DeleteForAccount(ctx, used.AccountID)
}
