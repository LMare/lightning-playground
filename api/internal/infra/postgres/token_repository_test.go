package postgres_test

import (
	"context"
	"database/sql"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/Lmare/lightning-playground/api/internal/business/account/domain"
	"github.com/Lmare/lightning-playground/api/internal/infra/postgres"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newToken(hash string, accountID string, purpose domain.TokenPurpose, created time.Time, ttl time.Duration) domain.Token {
	return domain.Token{Hash: []byte(hash), AccountID: accountID, Purpose: purpose, CreatedAt: created, ExpiresAt: created.Add(ttl)}
}

func countTokens(t *testing.T, db *sql.DB) int {
	t.Helper()
	var n int
	require.NoError(t, db.QueryRow("SELECT count(*) FROM account_tokens").Scan(&n))
	return n
}

// fake-mailbox case 27: a new token revokes the older unused one of the same account and purpose.
func TestTokenRepository_CreateRevokesOlderUnusedToken(t *testing.T) {
	ctx := context.Background()
	db := newDatabase(t)
	accounts := postgres.NewPostgresAccountRepository(db)
	tokens := postgres.NewPostgresTokenRepository(db)
	now := time.Now().UTC().Truncate(time.Millisecond)

	alice, err := accounts.Create(ctx, account("alice", "", domain.RoleUser))
	require.NoError(t, err)
	bob, err := accounts.Create(ctx, account("bob", "", domain.RoleUser))
	require.NoError(t, err)

	require.NoError(t, tokens.Create(ctx, newToken("alice-reset-1", alice.ID, domain.TokenReset, now, time.Hour)))
	require.NoError(t, tokens.Create(ctx, newToken("alice-invite", alice.ID, domain.TokenInvite, now, time.Hour)))
	require.NoError(t, tokens.Create(ctx, newToken("bob-reset", bob.ID, domain.TokenReset, now, time.Hour)))
	require.NoError(t, tokens.Create(ctx, newToken("alice-reset-2", alice.ID, domain.TokenReset, now, time.Hour)))

	_, err = tokens.Find(ctx, []byte("alice-reset-1"), now)
	assert.ErrorIs(t, err, domain.ErrInvalidToken)
	for _, hash := range []string{"alice-reset-2", "alice-invite", "bob-reset"} {
		_, err := tokens.Find(ctx, []byte(hash), now)
		assert.NoError(t, err, hash)
	}

	// an already used token is not touched by a new request, and does not come back
	consumed, err := tokens.Consume(ctx, []byte("alice-reset-2"), now)
	require.NoError(t, err)
	assert.Equal(t, alice.ID, consumed.AccountID)
	assert.Equal(t, domain.TokenReset, consumed.Purpose)
	require.NoError(t, tokens.Create(ctx, newToken("alice-reset-3", alice.ID, domain.TokenReset, now, time.Hour)))
	_, err = tokens.Find(ctx, []byte("alice-reset-2"), now)
	assert.ErrorIs(t, err, domain.ErrInvalidToken)
}

// fake-mailbox case 27: Find reads, Consume is single use, expiry is judged at the given time.
func TestTokenRepository_SingleUseAndExpiry(t *testing.T) {
	ctx := context.Background()
	db := newDatabase(t)
	accounts := postgres.NewPostgresAccountRepository(db)
	tokens := postgres.NewPostgresTokenRepository(db)
	now := time.Now().UTC().Truncate(time.Millisecond)

	alice, err := accounts.Create(ctx, account("alice", "", domain.RoleUser))
	require.NoError(t, err)
	bob, err := accounts.Create(ctx, account("bob", "", domain.RoleUser))
	require.NoError(t, err)
	require.NoError(t, tokens.Create(ctx, newToken("once", alice.ID, domain.TokenInvite, now, domain.InviteTTL)))
	require.NoError(t, tokens.Create(ctx, newToken("early", bob.ID, domain.TokenInvite, now, domain.InviteTTL)))

	_, err = tokens.Find(ctx, []byte("once"), now)
	require.NoError(t, err)
	_, err = tokens.Find(ctx, []byte("once"), now)
	require.NoError(t, err, "Find does not use the token")

	_, err = tokens.Consume(ctx, []byte("once"), now)
	require.NoError(t, err)
	_, err = tokens.Consume(ctx, []byte("once"), now)
	assert.ErrorIs(t, err, domain.ErrInvalidToken)
	_, err = tokens.Find(ctx, []byte("once"), now)
	assert.ErrorIs(t, err, domain.ErrInvalidToken)

	_, err = tokens.Find(ctx, []byte("early"), now.Add(domain.InviteTTL+time.Second))
	assert.ErrorIs(t, err, domain.ErrInvalidToken)
	_, err = tokens.Consume(ctx, []byte("early"), now.Add(domain.InviteTTL+time.Second))
	assert.ErrorIs(t, err, domain.ErrInvalidToken)
	_, err = tokens.Consume(ctx, []byte("early"), now.Add(domain.InviteTTL-time.Second))
	assert.NoError(t, err, "a refused late attempt does not burn the token")

	_, err = tokens.Consume(ctx, []byte("unknown"), now)
	assert.ErrorIs(t, err, domain.ErrInvalidToken)
}

// fake-mailbox case 18 and 27: two concurrent consumers of one token, exactly one wins.
func TestTokenRepository_ConcurrentConsumeHasOneWinner(t *testing.T) {
	ctx := context.Background()
	db := newDatabase(t)
	accounts := postgres.NewPostgresAccountRepository(db)
	tokens := postgres.NewPostgresTokenRepository(db)
	now := time.Now().UTC().Truncate(time.Millisecond)

	alice, err := accounts.Create(ctx, account("alice", "", domain.RoleUser))
	require.NoError(t, err)

	for round := 0; round < 10; round++ {
		hash := fmt.Sprintf("race-%d", round)
		require.NoError(t, tokens.Create(ctx, newToken(hash, alice.ID, domain.TokenReset, now, time.Hour)))

		start := make(chan struct{})
		results := make([]error, 4)
		var wg sync.WaitGroup
		for i := range results {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				_, results[i] = tokens.Consume(ctx, []byte(hash), now)
			}()
		}
		close(start)
		wg.Wait()

		winners := 0
		for _, err := range results {
			if err == nil {
				winners++
			} else {
				assert.ErrorIs(t, err, domain.ErrInvalidToken, "round %d", round)
			}
		}
		assert.Equal(t, 1, winners, "round %d", round)
	}
}

// fake-mailbox case 27: tokens go with their account.
func TestTokenRepository_CascadesOnAccountDelete(t *testing.T) {
	ctx := context.Background()
	db := newDatabase(t)
	accounts := postgres.NewPostgresAccountRepository(db)
	tokens := postgres.NewPostgresTokenRepository(db)
	now := time.Now().UTC()

	alice, err := accounts.Create(ctx, account("alice", "", domain.RoleUser))
	require.NoError(t, err)
	require.NoError(t, tokens.Create(ctx, newToken("gone", alice.ID, domain.TokenInvite, now, time.Hour)))
	require.Equal(t, 1, countTokens(t, db))

	_, err = db.Exec("DELETE FROM accounts WHERE id = $1", alice.ID)
	require.NoError(t, err)
	assert.Equal(t, 0, countTokens(t, db))
}

// fake-mailbox case 22 (repo part): the repository stores the hash it is given and nothing else
// of the token; the purpose is restricted to the two known ones.
func TestTokenRepository_StoresOnlyTheGivenHash(t *testing.T) {
	ctx := context.Background()
	db := newDatabase(t)
	accounts := postgres.NewPostgresAccountRepository(db)
	tokens := postgres.NewPostgresTokenRepository(db)
	now := time.Now().UTC()

	alice, err := accounts.Create(ctx, account("alice", "", domain.RoleUser))
	require.NoError(t, err)
	require.NoError(t, tokens.Create(ctx, newToken("the-hash", alice.ID, domain.TokenInvite, now, time.Hour)))

	var stored []byte
	require.NoError(t, db.QueryRow("SELECT token_hash FROM account_tokens").Scan(&stored))
	assert.Equal(t, []byte("the-hash"), stored)

	err = tokens.Create(ctx, newToken("bad-purpose", alice.ID, domain.TokenPurpose("other"), now, time.Hour))
	assert.Error(t, err, "the table refuses an unknown purpose")
}

// fake-mailbox case 27: the email is unique, stored as given (lower case by the domain), several
// accounts may have none, and it can be changed or cleared.
func TestAccountRepository_EmailIsUniqueAndOptional(t *testing.T) {
	ctx := context.Background()
	repo := postgres.NewPostgresAccountRepository(newDatabase(t))

	withEmail := account("alice", "", domain.RoleUser)
	withEmail.Email = "alice@example.com"
	alice, err := repo.Create(ctx, withEmail)
	require.NoError(t, err)
	assert.Equal(t, domain.Email("alice@example.com"), alice.Email)

	dup := account("bob", "", domain.RoleUser)
	dup.Email = "alice@example.com"
	_, err = repo.Create(ctx, dup)
	assert.ErrorIs(t, err, domain.ErrEmailTaken)

	bob, err := repo.Create(ctx, account("bob", "", domain.RoleUser))
	require.NoError(t, err)
	_, err = repo.Create(ctx, account("carol", "", domain.RoleUser))
	require.NoError(t, err, "any number of accounts without an email")

	assert.ErrorIs(t, repo.UpdateEmail(ctx, bob.ID, "alice@example.com"), domain.ErrEmailTaken)
	require.NoError(t, repo.UpdateEmail(ctx, bob.ID, "bob@example.com"))
	found, err := repo.FindByEmail(ctx, "bob@example.com")
	require.NoError(t, err)
	assert.Equal(t, bob.ID, found.ID)
	assert.Equal(t, domain.Email("bob@example.com"), found.Email)

	byID, err := repo.FindByID(ctx, alice.ID)
	require.NoError(t, err)
	assert.Equal(t, domain.Email("alice@example.com"), byID.Email)
	all, err := repo.FindAll(ctx)
	require.NoError(t, err)
	emails := map[domain.Username]domain.Email{}
	for _, a := range all {
		emails[a.Username] = a.Email
	}
	assert.Equal(t, domain.Email("alice@example.com"), emails["alice"])
	assert.Equal(t, domain.Email("bob@example.com"), emails["bob"])
	assert.Empty(t, emails["carol"])

	require.NoError(t, repo.UpdateEmail(ctx, bob.ID, ""))
	cleared, err := repo.FindByID(ctx, bob.ID)
	require.NoError(t, err)
	assert.Empty(t, cleared.Email)
	require.NoError(t, repo.UpdateEmail(ctx, alice.ID, ""), "several accounts may be cleared")

	_, err = repo.FindByEmail(ctx, "nobody@example.com")
	assert.ErrorIs(t, err, domain.ErrAccountNotFound)
	assert.ErrorIs(t, repo.UpdateEmail(ctx, "00000000-0000-0000-0000-000000000000", "x@example.com"), domain.ErrAccountNotFound)
}
