package application_test

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/Lmare/lightning-playground/api/internal/business/account/application"
	"github.com/Lmare/lightning-playground/api/internal/business/account/domain"
	"github.com/Lmare/lightning-playground/api/internal/business/account/port"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// oneAccount stores a single account. duringUpdate, when set, runs while the new password hash is
// being written, before it is in place.
type oneAccount struct {
	port.AccountRepository
	account      domain.Account
	duringUpdate func()
}

func (r *oneAccount) FindByID(context.Context, string) (domain.Account, error) {
	return r.account, nil
}

func (r *oneAccount) UpdatePasswordHash(_ context.Context, _ string, hash []byte) error {
	if r.duringUpdate != nil {
		r.duringUpdate()
	}
	r.account.PasswordHash = bytes.Clone(hash)
	return nil
}

// storedSessions keeps sessions in memory; deleteErr makes the revocation fail.
type storedSessions struct {
	port.SessionRepository
	sessions  []domain.Session
	deleteErr error
}

func (r *storedSessions) Create(_ context.Context, session domain.Session) error {
	r.sessions = append(r.sessions, session)
	return nil
}

func (r *storedSessions) DeleteForAccount(_ context.Context, accountID string) error {
	if r.deleteErr != nil {
		return r.deleteErr
	}
	r.sessions = slices.DeleteFunc(r.sessions, func(s domain.Session) bool { return s.AccountID == accountID })
	return nil
}

func (r *storedSessions) DeleteExpired(context.Context, time.Time, time.Time) error { return nil }

const accountID = "alice-id"

var oldHash = []byte("hashed:old-password")

// passwordChange wires the use case on an account signed in twice.
func passwordChange() (*application.AuthService, *oneAccount, *storedSessions) {
	accounts := &oneAccount{account: domain.Account{ID: accountID, Username: "alice", Role: domain.RoleUser, PasswordHash: bytes.Clone(oldHash)}}
	sessions := &storedSessions{sessions: []domain.Session{
		{TokenHash: []byte("here"), AccountID: accountID},
		{TokenHash: []byte("elsewhere"), AccountID: accountID},
	}}
	return application.NewAuthService(accounts, sessions, &spyHasher{}, fixedClock{now}), accounts, sessions
}

func changePassword(auth *application.AuthService) (string, error) {
	return auth.ChangePassword(context.Background(), accountID, "old-password", "new-password", "new-password")
}

func tokenHashes(sessions []domain.Session) []string {
	hashes := []string{}
	for _, s := range sessions {
		hashes = append(hashes, string(s.TokenHash))
	}
	return hashes
}

// users-admin follow-up F3: when the sessions cannot be revoked, the password does not change.
func TestChangePassword_FailedRevocationKeepsTheOldPassword(t *testing.T) {
	auth, accounts, sessions := passwordChange()
	sessions.deleteErr = errors.New("database down")

	token, err := changePassword(auth)

	assert.Error(t, err)
	assert.Empty(t, token)
	assert.Equal(t, oldHash, accounts.account.PasswordHash, "the new password must not be in place with the old sessions")
	assert.Equal(t, []string{"here", "elsewhere"}, tokenHashes(sessions.sessions), "no session is opened")
}

// users-admin follow-up F3: at no moment is the new password in place next to an old session, even
// if the api stops right after writing it.
func TestChangePassword_RevokesTheSessionsBeforeTheNewPasswordIsInPlace(t *testing.T) {
	auth, accounts, sessions := passwordChange()
	var atUpdate []string
	updated := false
	accounts.duringUpdate = func() { atUpdate, updated = tokenHashes(sessions.sessions), true }

	token, err := changePassword(auth)

	require.NoError(t, err)
	assert.NotEmpty(t, token)
	require.True(t, updated)
	assert.Empty(t, atUpdate, "sessions still valid when the new password is written")
	assert.Len(t, sessions.sessions, 1, "only the new session remains")
}

// users-admin follow-up F3: a login with the old password racing the change does not survive it.
func TestChangePassword_RevokesASessionOpenedDuringTheChange(t *testing.T) {
	auth, accounts, sessions := passwordChange()
	accounts.duringUpdate = func() {
		sessions.sessions = append(sessions.sessions, domain.Session{TokenHash: []byte("racing"), AccountID: accountID})
	}

	_, err := changePassword(auth)

	require.NoError(t, err)
	assert.NotContains(t, tokenHashes(sessions.sessions), "racing")
	assert.Len(t, sessions.sessions, 1, "only the new session remains")
}
