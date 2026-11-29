package postgres_test

import (
	"context"
	"testing"
	"time"

	"github.com/Lmare/lightning-playground/api/internal/business/account/domain"
	"github.com/Lmare/lightning-playground/api/internal/infra/postgres"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// sessionStore has two accounts to own sessions.
func sessionStore(t *testing.T) (*postgres.PostgresSessionRepository, string, string) {
	t.Helper()
	db := newDatabase(t)
	accounts := postgres.NewPostgresAccountRepository(db)
	alice, err := accounts.Create(context.Background(), account("alice", "", domain.RoleUser))
	require.NoError(t, err)
	bob, err := accounts.Create(context.Background(), account("bob", "", domain.RoleUser))
	require.NoError(t, err)
	return postgres.NewPostgresSessionRepository(db), alice.ID, bob.ID
}

// moment is a time Postgres stores without loss.
var moment = time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)

func storedSession(t *testing.T, repo *postgres.PostgresSessionRepository, token, accountID string, lastSeen, expires time.Time) domain.Session {
	t.Helper()
	session := domain.Session{
		TokenHash:  []byte(token),
		AccountID:  accountID,
		CreatedAt:  moment.Add(-time.Hour),
		LastSeenAt: lastSeen,
		ExpiresAt:  expires,
	}
	require.NoError(t, repo.Create(context.Background(), session))
	return session
}

func assertStored(t *testing.T, repo *postgres.PostgresSessionRepository, stored bool, tokens ...string) {
	t.Helper()
	for _, token := range tokens {
		_, err := repo.Find(context.Background(), []byte(token))
		if stored {
			assert.NoError(t, err, "session %s is kept", token)
		} else {
			assert.ErrorIs(t, err, domain.ErrSessionInvalid, "session %s is gone", token)
		}
	}
}

// users-admin follow-up F5
func TestSessionRepository_StoresAndTouches(t *testing.T) {
	ctx := context.Background()
	repo, alice, _ := sessionStore(t)
	assertStored(t, repo, false, "never-issued")
	created := storedSession(t, repo, "token", alice, moment, moment.Add(24*time.Hour))

	found, err := repo.Find(ctx, []byte("token"))

	require.NoError(t, err)
	assert.Equal(t, created.TokenHash, found.TokenHash)
	assert.Equal(t, alice, found.AccountID)
	assert.True(t, created.CreatedAt.Equal(found.CreatedAt), "created at %s", found.CreatedAt)
	assert.True(t, created.LastSeenAt.Equal(found.LastSeenAt), "last seen at %s", found.LastSeenAt)
	assert.True(t, created.ExpiresAt.Equal(found.ExpiresAt), "expires at %s", found.ExpiresAt)

	require.NoError(t, repo.Touch(ctx, []byte("token"), moment.Add(time.Minute)))

	touched, err := repo.Find(ctx, []byte("token"))
	require.NoError(t, err)
	assert.True(t, moment.Add(time.Minute).Equal(touched.LastSeenAt), "last seen at %s", touched.LastSeenAt)
	assert.True(t, created.ExpiresAt.Equal(touched.ExpiresAt), "activity never extends the expiry")
}

// users-admin follow-up F5: logout and password change revoke exactly what they should.
func TestSessionRepository_Delete(t *testing.T) {
	ctx := context.Background()
	repo, alice, bob := sessionStore(t)
	for token, owner := range map[string]string{"alice-1": alice, "alice-2": alice, "alice-3": alice, "bob-1": bob} {
		storedSession(t, repo, token, owner, moment, moment.Add(24*time.Hour))
	}

	require.NoError(t, repo.Delete(ctx, []byte("alice-1")))

	assertStored(t, repo, false, "alice-1")
	assertStored(t, repo, true, "alice-2", "alice-3", "bob-1")

	require.NoError(t, repo.DeleteForAccount(ctx, alice))

	assertStored(t, repo, false, "alice-2", "alice-3")
	assertStored(t, repo, true, "bob-1")
}

// users-admin follow-up F5: expiring at or before now, or last seen at or before idleSince.
func TestSessionRepository_DeleteExpiredBoundaries(t *testing.T) {
	ctx := context.Background()
	repo, alice, _ := sessionStore(t)
	now, idleSince := moment, moment.Add(-domain.SessionIdleTimeout)
	active, later := now.Add(-time.Minute), now.Add(time.Hour)

	storedSession(t, repo, "expired-before", alice, active, now.Add(-time.Microsecond))
	storedSession(t, repo, "expiring-now", alice, active, now)
	storedSession(t, repo, "expiring-after", alice, active, now.Add(time.Microsecond))
	storedSession(t, repo, "idle-before", alice, idleSince.Add(-time.Microsecond), later)
	storedSession(t, repo, "idle-since", alice, idleSince, later)
	storedSession(t, repo, "seen-after", alice, idleSince.Add(time.Microsecond), later)

	require.NoError(t, repo.DeleteExpired(ctx, now, idleSince))

	assertStored(t, repo, false, "expired-before", "expiring-now", "idle-before", "idle-since")
	assertStored(t, repo, true, "expiring-after", "seen-after")
}
