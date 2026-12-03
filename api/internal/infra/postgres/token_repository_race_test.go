package postgres_test

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/Lmare/lightning-playground/api/internal/business/account/domain"
	"github.com/Lmare/lightning-playground/api/internal/infra/postgres"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fake-mailbox, review of slice A: two concurrent requests for a link (a double click on "send
// invite") must not leave two valid links for the same account and purpose.
func TestTokenRepository_ConcurrentCreateLeavesOneValidToken(t *testing.T) {
	ctx := context.Background()
	db := newDatabase(t)
	accounts := postgres.NewPostgresAccountRepository(db)
	tokens := postgres.NewPostgresTokenRepository(db)
	now := time.Now().UTC().Truncate(time.Millisecond)

	alice, err := accounts.Create(ctx, account("alice", "", domain.RoleUser))
	require.NoError(t, err)

	for round := 0; round < 20; round++ {
		start := make(chan struct{})
		results := make([]error, 4)
		var wg sync.WaitGroup
		for i := range results {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				results[i] = tokens.Create(ctx, newToken(fmt.Sprintf("race-%d-%d", round, i), alice.ID, domain.TokenInvite, now, time.Hour))
			}()
		}
		close(start)
		wg.Wait()

		succeeded := 0
		for _, err := range results {
			if err == nil {
				succeeded++
			}
		}
		assert.GreaterOrEqual(t, succeeded, 1, "round %d: a request wins (the others may be refused)", round)

		var unused int
		require.NoError(t, db.QueryRow(
			"SELECT count(*) FROM account_tokens WHERE account_id = $1 AND purpose = 'invite' AND used_at IS NULL", alice.ID).Scan(&unused))
		assert.Equal(t, 1, unused, "round %d: one unused link left", round)
	}
}
