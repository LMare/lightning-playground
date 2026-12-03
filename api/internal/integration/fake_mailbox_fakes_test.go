package integration

import (
	"bytes"
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Lmare/lightning-playground/api/internal/business/account/domain"
	"github.com/Lmare/lightning-playground/api/internal/business/account/port"
	"github.com/Lmare/lightning-playground/api/internal/testsupport"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// These tests pin the contract of the fakes the later slices rely on (they live in this package
// because testsupport has no tests of its own).

func sampleToken(hash string, accountID string, purpose domain.TokenPurpose, created time.Time, ttl time.Duration) domain.Token {
	return domain.Token{Hash: []byte(hash), AccountID: accountID, Purpose: purpose, CreatedAt: created, ExpiresAt: created.Add(ttl)}
}

// fake-mailbox case 18 (unit on the fake): single use.
func TestFakeTokenRepo_ConsumeIsSingleUse(t *testing.T) {
	ctx := context.Background()
	repo := testsupport.NewFakeTokenRepo()
	now := time.Now()
	require.NoError(t, repo.Create(ctx, sampleToken("h1", "a1", domain.TokenInvite, now, time.Hour)))

	found, err := repo.Find(ctx, []byte("h1"), now)
	require.NoError(t, err)
	assert.Equal(t, "a1", found.AccountID)
	_, err = repo.Find(ctx, []byte("h1"), now)
	assert.NoError(t, err, "Find only reads")

	consumed, err := repo.Consume(ctx, []byte("h1"), now)
	require.NoError(t, err)
	assert.Equal(t, "a1", consumed.AccountID)
	assert.Equal(t, domain.TokenInvite, consumed.Purpose)

	_, err = repo.Consume(ctx, []byte("h1"), now)
	assert.ErrorIs(t, err, domain.ErrInvalidToken)
	_, err = repo.Find(ctx, []byte("h1"), now)
	assert.ErrorIs(t, err, domain.ErrInvalidToken)
}

// fake-mailbox case 18: two concurrent consumers, exactly one wins.
func TestFakeTokenRepo_ConcurrentConsumeHasOneWinner(t *testing.T) {
	ctx := context.Background()
	repo := testsupport.NewFakeTokenRepo()
	now := time.Now()
	for round := 0; round < 20; round++ {
		hash := []byte{byte(round)}
		require.NoError(t, repo.Create(ctx, domain.Token{Hash: hash, AccountID: "a1", Purpose: domain.TokenReset, CreatedAt: now, ExpiresAt: now.Add(time.Hour)}))

		var wins, losses atomic.Int32
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i := 0; i < 2; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				_, err := repo.Consume(ctx, hash, now)
				switch {
				case err == nil:
					wins.Add(1)
				case errors.Is(err, domain.ErrInvalidToken):
					losses.Add(1)
				}
			}()
		}
		close(start)
		wg.Wait()
		assert.EqualValues(t, 1, wins.Load(), "round %d", round)
		assert.EqualValues(t, 1, losses.Load(), "round %d", round)
	}
}

// fake-mailbox cases 6 and 14: the expiry is judged at the `now` given.
func TestFakeTokenRepo_ExpiryFollowsNow(t *testing.T) {
	ctx := context.Background()
	repo := testsupport.NewFakeTokenRepo()
	issued := time.Now()
	require.NoError(t, repo.Create(ctx, sampleToken("early", "a1", domain.TokenInvite, issued, domain.InviteTTL)))
	require.NoError(t, repo.Create(ctx, sampleToken("late", "a2", domain.TokenInvite, issued, domain.InviteTTL)))

	_, err := repo.Consume(ctx, []byte("early"), issued.Add(domain.InviteTTL-time.Second))
	assert.NoError(t, err)

	_, err = repo.Find(ctx, []byte("late"), issued.Add(domain.InviteTTL+time.Second))
	assert.ErrorIs(t, err, domain.ErrInvalidToken)
	_, err = repo.Consume(ctx, []byte("late"), issued.Add(domain.InviteTTL+time.Second))
	assert.ErrorIs(t, err, domain.ErrInvalidToken)

	_, err = repo.Find(ctx, []byte("unknown"), issued)
	assert.ErrorIs(t, err, domain.ErrInvalidToken)
}

// fake-mailbox case 8 and 16: a new link revokes the previous unused one of the same account and
// purpose, and only that one.
func TestFakeTokenRepo_CreateRevokesPreviousUnusedToken(t *testing.T) {
	ctx := context.Background()
	repo := testsupport.NewFakeTokenRepo()
	now := time.Now()
	require.NoError(t, repo.Create(ctx, sampleToken("old", "a1", domain.TokenReset, now, time.Hour)))
	require.NoError(t, repo.Create(ctx, sampleToken("other-purpose", "a1", domain.TokenInvite, now, time.Hour)))
	require.NoError(t, repo.Create(ctx, sampleToken("other-account", "a2", domain.TokenReset, now, time.Hour)))
	require.NoError(t, repo.Create(ctx, sampleToken("new", "a1", domain.TokenReset, now, time.Hour)))

	_, err := repo.Find(ctx, []byte("old"), now)
	assert.ErrorIs(t, err, domain.ErrInvalidToken)
	for _, hash := range []string{"new", "other-purpose", "other-account"} {
		_, err := repo.Find(ctx, []byte(hash), now)
		assert.NoError(t, err, hash)
	}
}

// fake-mailbox case 22 (repo part): the fake stores what it is given, which must be a hash; this
// pins that it keeps no plain text of its own and that rows are copies.
func TestFakeTokenRepo_RowsAreTheHashesGiven(t *testing.T) {
	ctx := context.Background()
	repo := testsupport.NewFakeTokenRepo()
	now := time.Now()
	hash := []byte("sha256-of-the-token")
	require.NoError(t, repo.Create(ctx, sampleToken("sha256-of-the-token", "a1", domain.TokenInvite, now, time.Hour)))

	rows := repo.All()
	require.Len(t, rows, 1)
	assert.Equal(t, hash, rows[0].Hash)
	rows[0].Hash[0] = 'X'
	assert.Equal(t, hash, repo.All()[0].Hash, "All returns copies")
}

// fake-mailbox design: the fake mailer captures messages, can fail, and gives the token of the last.
func TestFakeMailer_CapturesAndFails(t *testing.T) {
	ctx := context.Background()
	mailer := testsupport.NewFakeMailer()
	assert.Empty(t, mailer.Sent())
	assert.Empty(t, mailer.TokenFromLast(), "no mail, no token")

	require.NoError(t, mailer.Send(ctx, port.Message{To: "a@example.com", Subject: "s", Body: "open http://app.test/set-password?token=abc123 now"}))
	require.NoError(t, mailer.Send(ctx, port.Message{To: "b@example.com", Subject: "s2", Body: "http://app.test/set-password?token=def456\n"}))
	require.Len(t, mailer.Sent(), 2)
	assert.Equal(t, "b@example.com", mailer.Last().To)
	assert.Equal(t, "def456", mailer.TokenFromLast())

	boom := errors.New("smtp down")
	mailer.SetError(boom)
	assert.ErrorIs(t, mailer.Send(ctx, port.Message{To: "c@example.com"}), boom)
	assert.Len(t, mailer.Sent(), 2, "a failed send is not delivered")
	mailer.SetError(nil)
	assert.NoError(t, mailer.Send(ctx, port.Message{To: "c@example.com"}))
}

// fake-mailbox design: the harness wires the fakes and the account fake keeps emails unique,
// case-insensitively, and findable.
func TestHarness_ExposesMailFakes(t *testing.T) {
	h := testsupport.NewTestHarness()
	assert.NotNil(t, h.Mailer)
	assert.NotNil(t, h.TokenRepo)

	ctx := context.Background()
	a, err := h.AccountRepo.Create(ctx, domain.Account{Username: "mail-a", Role: domain.RoleUser, PasswordHash: []byte("x"), Email: "a@example.com"})
	require.NoError(t, err)
	assert.Equal(t, domain.Email("a@example.com"), a.Email)

	_, err = h.AccountRepo.Create(ctx, domain.Account{Username: "mail-dup", Role: domain.RoleUser, PasswordHash: []byte("x"), Email: "a@example.com"})
	assert.ErrorIs(t, err, domain.ErrEmailTaken)

	// several accounts without an email are fine
	_, err = h.AccountRepo.Create(ctx, domain.Account{Username: "no-mail-1", Role: domain.RoleUser, PasswordHash: []byte("x")})
	require.NoError(t, err)
	b, err := h.AccountRepo.Create(ctx, domain.Account{Username: "no-mail-2", Role: domain.RoleUser, PasswordHash: []byte("x")})
	require.NoError(t, err)

	found, err := h.AccountRepo.FindByEmail(ctx, "a@example.com")
	require.NoError(t, err)
	assert.Equal(t, a.ID, found.ID)
	_, err = h.AccountRepo.FindByEmail(ctx, "nobody@example.com")
	assert.ErrorIs(t, err, domain.ErrAccountNotFound)

	assert.ErrorIs(t, h.AccountRepo.UpdateEmail(ctx, b.ID, "a@example.com"), domain.ErrEmailTaken)
	require.NoError(t, h.AccountRepo.UpdateEmail(ctx, b.ID, "b@example.com"))
	require.NoError(t, h.AccountRepo.UpdateEmail(ctx, b.ID, ""), "empty clears")
	cleared, err := h.AccountRepo.FindByID(ctx, b.ID)
	require.NoError(t, err)
	assert.Empty(t, cleared.Email)
	assert.ErrorIs(t, h.AccountRepo.UpdateEmail(ctx, "missing", "m@example.com"), domain.ErrAccountNotFound)
	assert.True(t, bytes.Equal([]byte("x"), cleared.PasswordHash))
}
