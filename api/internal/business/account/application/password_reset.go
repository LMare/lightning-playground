package application

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log"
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
	// mailer is nil when mail is disabled.
	mailer  port.Mailer
	baseURL string
}

// WithMailer lets the service mail reset links, built on baseURL. It returns the receiver.
func (s *PasswordResetService) WithMailer(mailer port.Mailer, baseURL string) *PasswordResetService {
	s.mailer = mailer
	s.baseURL = baseURL
	return s
}

// RequestReset mails a reset link to the account that owns the email. It never tells the caller
// whether the address is known: a malformed or unknown address, a missing mailer and a mail failure
// are only logged (without the address or the link) and return nil.
func (s *PasswordResetService) RequestReset(ctx context.Context, rawEmail string) error {
	if s.mailer == nil {
		log.Printf("[WARN] password reset requested but mail is disabled")
		return nil
	}
	email, err := domain.ParseEmail(rawEmail)
	if err != nil {
		log.Printf("[WARN] password reset requested with an invalid email")
		return nil
	}
	account, err := s.accounts.FindByEmail(ctx, email)
	if errors.Is(err, domain.ErrAccountNotFound) {
		log.Printf("[WARN] password reset requested for an unknown email")
		return nil
	}
	if err != nil {
		log.Printf("[WARN] password reset: cannot look the email up: %v", err)
		return nil
	}
	token, err := issueToken(ctx, s.tokens, s.clock, account.ID, domain.TokenReset, domain.ResetTTL)
	if err != nil {
		log.Printf("[WARN] password reset: cannot store the link: %v", err)
		return nil
	}
	err = s.mailer.Send(ctx, port.Message{
		To:      string(account.Email),
		Subject: "Reset your Lightning Playground password",
		Body: "A password reset was requested for your Lightning Playground account.\n\n" +
			"Open this link within an hour to choose a new password:\n" + setPasswordLink(s.baseURL, token) +
			"\n\nIf you did not ask for it, ignore this message.\n",
	})
	if err != nil {
		log.Printf("[WARN] password reset: the mail was not sent")
	}
	return nil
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
