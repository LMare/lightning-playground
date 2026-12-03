package application

import (
	"context"
	"crypto/rand"
	"errors"
	"log"
	"strings"
	"time"

	"github.com/Lmare/lightning-playground/api/internal/business/account/domain"
	"github.com/Lmare/lightning-playground/api/internal/business/account/port"
)

// touchInterval limits how often the activity of a session is written.
const touchInterval = time.Minute

// AuthService signs accounts in and out.
type AuthService struct {
	accounts port.AccountRepository
	sessions port.SessionRepository
	hasher   port.PasswordHasher
	clock    port.Clock
	// dummyHash is compared when the username is unknown, so that it takes as long as a wrong
	// password.
	dummyHash []byte
}

// NewAuthService builds the authentication use cases.
func NewAuthService(accounts port.AccountRepository, sessions port.SessionRepository, hasher port.PasswordHasher, clock port.Clock) *AuthService {
	random := make([]byte, 32)
	rand.Read(random) // never returns an error
	dummyHash, err := hasher.Hash(random)
	if err != nil {
		log.Printf("[WARN] cannot hash the dummy password: %v", err)
	}
	return &AuthService{accounts: accounts, sessions: sessions, hasher: hasher, clock: clock, dummyHash: dummyHash}
}

// Login checks the credentials and opens a session. An unknown username and a wrong password are
// both domain.ErrInvalidCredentials.
func (s *AuthService) Login(ctx context.Context, username, password string) (string, domain.Principal, error) {
	account, found, err := s.findByRawUsername(ctx, username)
	if err != nil {
		return "", domain.Principal{}, err
	}
	hash := s.dummyHash
	if found {
		hash = account.PasswordHash
	}
	if !s.passwordMatches(hash, password) || !found {
		return "", domain.Principal{}, domain.ErrInvalidCredentials
	}

	token, err := openSession(ctx, s.sessions, s.clock, account.ID)
	if err != nil {
		return "", domain.Principal{}, err
	}
	return token, domain.PrincipalOf(account), nil
}

func (s *AuthService) findByRawUsername(ctx context.Context, raw string) (domain.Account, bool, error) {
	username, err := domain.ParseUsername(raw)
	if err != nil {
		return domain.Account{}, false, nil
	}
	account, err := s.accounts.FindByUsername(ctx, username)
	if errors.Is(err, domain.ErrAccountNotFound) {
		return domain.Account{}, false, nil
	}
	if err != nil {
		return domain.Account{}, false, err
	}
	return account, true, nil
}

// passwordMatches compares even a password that is too long, which never matches: the hasher
// would only look at its beginning.
func (s *AuthService) passwordMatches(hash []byte, password string) bool {
	matches := s.hasher.Compare(hash, []byte(password)) == nil
	return matches && len(password) <= domain.MaxPasswordBytes
}

// Authenticate returns who owns the session token, as the account is now (role, node). It returns
// domain.ErrSessionInvalid for an unknown or expired session.
func (s *AuthService) Authenticate(ctx context.Context, token string) (domain.Principal, error) {
	if token == "" {
		return domain.Principal{}, domain.ErrSessionInvalid
	}
	hash := hashSecret(token)
	session, err := s.sessions.Find(ctx, hash)
	if err != nil {
		return domain.Principal{}, err
	}
	now := s.clock.Now()
	if !session.IsValid(now) {
		if err := s.sessions.Delete(ctx, hash); err != nil {
			log.Printf("[WARN] cannot delete an expired session: %v", err)
		}
		return domain.Principal{}, domain.ErrSessionInvalid
	}
	account, err := s.accounts.FindByID(ctx, session.AccountID)
	if errors.Is(err, domain.ErrAccountNotFound) {
		return domain.Principal{}, domain.ErrSessionInvalid
	}
	if err != nil {
		return domain.Principal{}, err
	}
	if now.Sub(session.LastSeenAt) >= touchInterval {
		if err := s.sessions.Touch(ctx, hash, now); err != nil {
			return domain.Principal{}, err
		}
	}
	return domain.PrincipalOf(account), nil
}

// CheckSession tells whether the session of the token is still valid, without counting as activity:
// it writes nothing, so that watching a session never keeps it alive. It returns
// domain.ErrSessionInvalid for an unknown or expired session.
func (s *AuthService) CheckSession(ctx context.Context, token string) error {
	session, err := s.sessions.Find(ctx, hashSecret(token))
	if err != nil {
		return err
	}
	if !session.IsValid(s.clock.Now()) {
		return domain.ErrSessionInvalid
	}
	return nil
}

// Logout ends the session of the token.
func (s *AuthService) Logout(ctx context.Context, token string) error {
	return s.sessions.Delete(ctx, hashSecret(token))
}

// ChangeEmail sets the email of the account, or clears it when rawEmail is blank. A wrong current
// password is domain.ErrInvalidCredentials; an address used by another account is
// domain.ErrEmailTaken. Sessions are kept.
func (s *AuthService) ChangeEmail(ctx context.Context, accountID, currentPassword, rawEmail string) error {
	account, err := s.accounts.FindByID(ctx, accountID)
	if err != nil {
		return err
	}
	if !s.passwordMatches(account.PasswordHash, currentPassword) {
		return domain.ErrInvalidCredentials
	}
	var email domain.Email
	if strings.TrimSpace(rawEmail) != "" {
		if email, err = domain.ParseEmail(rawEmail); err != nil {
			return err
		}
	}
	if email == account.Email {
		return nil
	}
	return s.accounts.UpdateEmail(ctx, accountID, email)
}

// ChangePassword replaces the password of the account, ends every one of its sessions and returns
// the token of a new one. A wrong current password is domain.ErrInvalidCredentials.
func (s *AuthService) ChangePassword(ctx context.Context, accountID, current, password, confirmation string) (string, error) {
	account, err := s.accounts.FindByID(ctx, accountID)
	if err != nil {
		return "", err
	}
	if !s.passwordMatches(account.PasswordHash, current) {
		return "", domain.ErrInvalidCredentials
	}
	if err := domain.ValidateNewPassword([]byte(password), []byte(confirmation)); err != nil {
		return "", err
	}
	hash, err := s.hasher.Hash([]byte(password))
	if err != nil {
		return "", err
	}
	// the sessions go first: when they cannot be ended, the password does not change
	if err := s.sessions.DeleteForAccount(ctx, accountID); err != nil {
		return "", err
	}
	if err := s.accounts.UpdatePasswordHash(ctx, accountID, hash); err != nil {
		return "", err
	}
	// again: someone may have signed in with the old password in between
	if err := s.sessions.DeleteForAccount(ctx, accountID); err != nil {
		return "", err
	}
	return openSession(ctx, s.sessions, s.clock, accountID)
}
