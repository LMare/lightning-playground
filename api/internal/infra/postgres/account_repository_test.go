package postgres_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/Lmare/lightning-playground/api/internal/business/account/domain"
	"github.com/Lmare/lightning-playground/api/internal/infra/postgres"
	migrate "github.com/golang-migrate/migrate/v4"
	migratepg "github.com/golang-migrate/migrate/v4/database/postgres"
	_ "github.com/golang-migrate/migrate/v4/source/file"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// These tests need a real server: TEST_POSTGRES_DSN is the URL of a database whose user may create
// databases, e.g. postgres://appuser:apppassword@localhost:5432/appdb?sslmode=disable
const dsnVariable = "TEST_POSTGRES_DSN"

// newDatabase creates a throwaway database with every migration applied.
func newDatabase(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv(dsnVariable)
	if dsn == "" {
		t.Skip(dsnVariable + " is not set")
	}
	target, err := url.Parse(dsn)
	require.NoError(t, err)
	require.NotEmpty(t, target.Scheme, "%s must be a postgres:// URL", dsnVariable)

	server, err := postgres.NewPostgresDB(dsn)
	require.NoError(t, err)
	t.Cleanup(func() { server.Close() })
	name := fmt.Sprintf("lp_test_%d", time.Now().UnixNano())
	_, err = server.Exec("CREATE DATABASE " + name)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := server.Exec("DROP DATABASE " + name + " WITH (FORCE)")
		assert.NoError(t, err)
	})

	target.Path = "/" + name
	db, err := postgres.NewPostgresDB(target.String())
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() }) // runs before the drop

	// the migration driver closes the connection pool it is given: it gets its own
	migrationDB, err := postgres.NewPostgresDB(target.String())
	require.NoError(t, err)
	driver, err := migratepg.WithInstance(migrationDB, &migratepg.Config{})
	require.NoError(t, err)
	_, file, _, ok := runtime.Caller(0)
	require.True(t, ok)
	migrations := filepath.Join(filepath.Dir(file), "..", "..", "..", "..", "migrations")
	m, err := migrate.NewWithDatabaseInstance("file://"+filepath.ToSlash(migrations), "postgres", driver)
	require.NoError(t, err)
	require.NoError(t, m.Up())
	sourceErr, databaseErr := m.Close()
	require.NoError(t, sourceErr)
	require.NoError(t, databaseErr)

	return db
}

func account(username, nodeID string, role domain.Role) domain.Account {
	return domain.Account{Username: domain.Username(username), Role: role, NodeID: nodeID, PasswordHash: []byte("hash-of-" + username)}
}

// users-admin case 28
func TestAccountRepository_UniqueConstraintsMapToDomainErrors(t *testing.T) {
	ctx := context.Background()
	repo := postgres.NewPostgresAccountRepository(newDatabase(t))

	alice, err := repo.Create(ctx, account("alice", "lnd-1", domain.RoleUser))
	require.NoError(t, err)
	require.NotEmpty(t, alice.ID)

	_, err = repo.Create(ctx, account("alice", "lnd-2", domain.RoleUser))
	assert.ErrorIs(t, err, domain.ErrUsernameTaken)
	_, err = repo.Create(ctx, account("bob", "lnd-1", domain.RoleUser))
	assert.ErrorIs(t, err, domain.ErrNodeAlreadyAssigned)

	// any number of accounts without a node
	bob, err := repo.Create(ctx, account("bob", "", domain.RoleUser))
	require.NoError(t, err)
	_, err = repo.Create(ctx, account("carol", "", domain.RoleUser))
	require.NoError(t, err)

	assert.ErrorIs(t, repo.AssignNode(ctx, bob.ID, "lnd-1"), domain.ErrNodeAlreadyAssigned)
	require.NoError(t, repo.AssignNode(ctx, alice.ID, ""))
	require.NoError(t, repo.AssignNode(ctx, bob.ID, "lnd-1"))

	found, err := repo.FindByUsername(ctx, "bob")
	require.NoError(t, err)
	assert.Equal(t, bob.ID, found.ID)
	assert.Equal(t, domain.RoleUser, found.Role)
	assert.Equal(t, "lnd-1", found.NodeID)
	assert.Equal(t, []byte("hash-of-bob"), found.PasswordHash)

	unassigned, err := repo.FindByID(ctx, alice.ID)
	require.NoError(t, err)
	assert.Empty(t, unassigned.NodeID)

	_, err = repo.FindByUsername(ctx, "nobody")
	assert.ErrorIs(t, err, domain.ErrAccountNotFound)
}

// users-admin case 28: two replicas completing the setup at once make exactly one admin.
func TestSetupRepository_ConcurrentCompleteSetupHasOneWinner(t *testing.T) {
	ctx := context.Background()
	db := newDatabase(t)
	accounts := postgres.NewPostgresAccountRepository(db)
	setups := postgres.NewPostgresSetupRepository(db)
	codeHash := []byte("0123456789abcdef0123456789abcdef")

	for round := 0; round < 10; round++ {
		_, err := db.Exec("TRUNCATE setup_state, setup_codes, accounts CASCADE")
		require.NoError(t, err)
		require.NoError(t, setups.AddCode(ctx, domain.SetupCode{Hash: codeHash, ExpiresAt: time.Now().Add(time.Hour)}))
		valid, err := setups.FindValidCode(ctx, codeHash, time.Now())
		require.NoError(t, err)
		require.True(t, valid)

		start := make(chan struct{})
		results := make([]error, 2)
		var wg sync.WaitGroup
		for i, name := range []string{"admin-a", "admin-b"} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				// different usernames and nodes: only the singleton can refuse the second one
				results[i] = setups.CompleteSetup(ctx, account(name, fmt.Sprintf("lnd-%d", i), domain.RoleAdmin))
			}()
		}
		close(start)
		wg.Wait()

		winners := 0
		for _, err := range results {
			if err == nil {
				winners++
				continue
			}
			assert.True(t, errors.Is(err, domain.ErrSetupDone), "round %d: the loser gets ErrSetupDone, got %v", round, err)
		}
		require.Equal(t, 1, winners, "round %d", round)

		all, err := accounts.FindAll(ctx)
		require.NoError(t, err)
		require.Len(t, all, 1, "round %d: one admin", round)
		assert.Equal(t, domain.RoleAdmin, all[0].Role)
		exists, err := accounts.AdminExists(ctx)
		require.NoError(t, err)
		assert.True(t, exists)
		valid, err = setups.FindValidCode(ctx, codeHash, time.Now())
		require.NoError(t, err)
		assert.False(t, valid, "round %d: every code is deleted", round)
	}
}

// users-admin case 28 (design: expired codes are not valid)
func TestSetupRepository_ExpiredCodeIsNotValid(t *testing.T) {
	ctx := context.Background()
	setups := postgres.NewPostgresSetupRepository(newDatabase(t))
	expiry := time.Now().Add(time.Hour)
	require.NoError(t, setups.AddCode(ctx, domain.SetupCode{Hash: []byte("code"), ExpiresAt: expiry}))

	valid, err := setups.FindValidCode(ctx, []byte("code"), expiry.Add(time.Second))
	require.NoError(t, err)
	assert.False(t, valid)
	valid, err = setups.FindValidCode(ctx, []byte("other"), time.Now())
	require.NoError(t, err)
	assert.False(t, valid)
}
