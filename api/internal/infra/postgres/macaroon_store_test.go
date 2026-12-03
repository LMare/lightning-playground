package postgres_test

import (
	"context"
	"database/sql"
	"sync"
	"testing"
	"time"

	"github.com/Lmare/lightning-playground/api/internal/business/account/domain"
	lightning "github.com/Lmare/lightning-playground/api/internal/business/lightning/domain"
	lnd "github.com/Lmare/lightning-playground/api/internal/infra/grpc/lnd"
	"github.com/Lmare/lightning-playground/api/internal/infra/postgres"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// users-admin slice 1c: node_credentials, shared by the api instances.

// ownership returns a new database where alice owns lnd-1 and bob lnd-2, their ids, and a way to
// change the node of an account.
func ownership(t *testing.T) (db *sql.DB, alice, bob string, move func(accountID, nodeID string)) {
	t.Helper()
	db = newDatabase(t)
	accounts := postgres.NewPostgresAccountRepository(db)
	first, err := accounts.Create(context.Background(), account("alice", "lnd-1", domain.RoleUser))
	require.NoError(t, err)
	second, err := accounts.Create(context.Background(), account("bob", "lnd-2", domain.RoleUser))
	require.NoError(t, err)
	move = func(accountID, nodeID string) {
		t.Helper()
		require.NoError(t, accounts.AssignNode(context.Background(), accountID, nodeID))
	}
	return db, first.ID, second.ID, move
}

// macaroonStore returns a store on a new database, and the ids of two accounts of it.
func macaroonStore(t *testing.T) (lnd.MacaroonStore, string, string) {
	t.Helper()
	db, alice, bob, _ := ownership(t)
	return postgres.NewPostgresMacaroonStore(db), alice, bob
}

func credentialRows(t *testing.T, db *sql.DB, ownerID string) (rows int) {
	t.Helper()
	require.NoError(t, db.QueryRow("SELECT count(*) FROM node_credentials WHERE owner_id = $1", ownerID).Scan(&rows))
	return rows
}

func TestMacaroonStore_ReserveCreatesOneCredentialPerOwner(t *testing.T) {
	ctx := context.Background()
	store, alice, bob := macaroonStore(t)

	first, err := store.Reserve(ctx, alice, "lnd-1")
	require.NoError(t, err)
	assert.Equal(t, lightning.NodeID("lnd-1"), first.NodeID)
	assert.GreaterOrEqual(t, first.RootKeyID, uint64(1000))
	assert.Empty(t, first.Macaroon)

	again, err := store.Reserve(ctx, alice, "lnd-1")
	require.NoError(t, err)
	assert.Equal(t, first.RootKeyID, again.RootKeyID)

	elsewhere, err := store.Reserve(ctx, alice, "lnd-3")
	require.NoError(t, err)
	assert.Equal(t, lightning.NodeID("lnd-1"), elsewhere.NodeID, "the existing credential, for the caller to revoke")
	assert.Equal(t, first.RootKeyID, elsewhere.RootKeyID)

	other, err := store.Reserve(ctx, bob, "lnd-2")
	require.NoError(t, err)
	assert.NotEqual(t, first.RootKeyID, other.RootKeyID)
}

func TestMacaroonStore_SaveAndDelete(t *testing.T) {
	ctx := context.Background()
	store, alice, bob := macaroonStore(t)
	first, err := store.Reserve(ctx, alice, "lnd-1")
	require.NoError(t, err)
	kept, err := store.Reserve(ctx, bob, "lnd-2")
	require.NoError(t, err)
	macaroon := []byte{0x02, 0x00, 0xff, 0x10}

	require.NoError(t, store.Save(ctx, alice, first.RootKeyID+500, []byte("of another root key")))
	read, err := store.Reserve(ctx, alice, "lnd-1")
	require.NoError(t, err)
	assert.Empty(t, read.Macaroon)

	require.NoError(t, store.Save(ctx, alice, first.RootKeyID, macaroon))
	read, err = store.Reserve(ctx, alice, "lnd-1")
	require.NoError(t, err)
	assert.Equal(t, macaroon, read.Macaroon)

	deleted, found, err := store.Delete(ctx, alice)
	require.NoError(t, err)
	assert.True(t, found)
	assert.Equal(t, lightning.NodeID("lnd-1"), deleted.NodeID)
	assert.Equal(t, first.RootKeyID, deleted.RootKeyID)
	_, found, err = store.Delete(ctx, alice)
	require.NoError(t, err)
	assert.False(t, found)

	// a bake ending after the revocation brings nothing back
	require.NoError(t, store.Save(ctx, alice, first.RootKeyID, macaroon))
	_, found, err = store.Delete(ctx, alice)
	require.NoError(t, err)
	assert.False(t, found)

	renewed, err := store.Reserve(ctx, alice, "lnd-1")
	require.NoError(t, err)
	assert.Empty(t, renewed.Macaroon)
	assert.NotContains(t, []uint64{first.RootKeyID, kept.RootKeyID}, renewed.RootKeyID, "a root key is never used twice")

	untouched, err := store.Reserve(ctx, bob, "lnd-2")
	require.NoError(t, err)
	assert.Equal(t, kept.RootKeyID, untouched.RootKeyID)
}

// users-admin 1c: a request of a former owner creates no credential.
func TestMacaroonStore_ReserveCreatesNothingForANodeNotOwned(t *testing.T) {
	ctx := context.Background()
	db, alice, _, move := ownership(t)
	store := postgres.NewPostgresMacaroonStore(db)
	refused := func(node lightning.NodeID, why string) {
		t.Helper()
		_, err := store.Reserve(ctx, alice, node)
		assert.ErrorIs(t, err, lightning.ErrNodeForbidden, why)
		assert.Zero(t, credentialRows(t, db, alice), why)
	}

	refused("lnd-3", "never assigned to the account")
	refused("lnd-2", "the node of another account")
	move(alice, "lnd-3")
	refused("lnd-1", "moved to another node")
	move(alice, "")
	refused("lnd-3", "unassigned")
}

// users-admin 1c: only a request for the node the account owns removes a credential as stale, and
// only the credential of another node.
func TestMacaroonStore_DeleteStaleIsForTheOwnerOfTheNode(t *testing.T) {
	ctx := context.Background()
	db, alice, bob, move := ownership(t)
	store := postgres.NewPostgresMacaroonStore(db)
	former, err := store.Reserve(ctx, alice, "lnd-1")
	require.NoError(t, err)
	require.NoError(t, store.Save(ctx, alice, former.RootKeyID, []byte("former-macaroon")))
	other, err := store.Reserve(ctx, bob, "lnd-2")
	require.NoError(t, err)
	removesNothing := func(node lightning.NodeID, why string) {
		t.Helper()
		_, found, err := store.DeleteStale(ctx, alice, node)
		require.NoError(t, err, why)
		assert.False(t, found, why)
		assert.Equal(t, 1, credentialRows(t, db, alice), why)
	}

	removesNothing("lnd-1", "the credential is for that node")
	removesNothing("lnd-3", "a node the account does not own")

	// the credential of lnd-1 is left behind, as after a failed revocation
	move(alice, "lnd-3")
	removesNothing("lnd-1", "asked for the former node")

	stale, found, err := store.DeleteStale(ctx, alice, "lnd-3")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, lnd.NodeCredential{NodeID: "lnd-1", RootKeyID: former.RootKeyID, Macaroon: []byte("former-macaroon")}, stale)
	assert.Zero(t, credentialRows(t, db, alice))
	_, found, err = store.DeleteStale(ctx, alice, "lnd-3")
	require.NoError(t, err)
	assert.False(t, found, "there is no credential")

	current, err := store.Reserve(ctx, alice, "lnd-3")
	require.NoError(t, err)
	removesNothing("lnd-1", "the former node leaves the credential of the new one")
	removesNothing("lnd-3", "the credential is for that node")
	kept, err := store.Reserve(ctx, alice, "lnd-3")
	require.NoError(t, err)
	assert.Equal(t, current.RootKeyID, kept.RootKeyID)

	untouched, err := store.Reserve(ctx, bob, "lnd-2")
	require.NoError(t, err)
	assert.Equal(t, other.RootKeyID, untouched.RootKeyID)
}

// users-admin 1c: a reservation overlapping a change of node waits for it, so that no credential
// can appear after the revocation which follows the change.
func TestMacaroonStore_ReserveWaitsForARunningNodeChange(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db, alice, _, _ := ownership(t)
	store := postgres.NewPostgresMacaroonStore(db)
	change, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer change.Rollback() // no effect once committed
	_, err = change.ExecContext(ctx, "UPDATE accounts SET node_id = 'lnd-3' WHERE id = $1", alice)
	require.NoError(t, err)

	reserved := make(chan error, 1)
	go func() {
		_, err := store.Reserve(ctx, alice, "lnd-1")
		reserved <- err
	}()
	require.Eventually(t, func() bool {
		var waiting int
		err := db.QueryRowContext(ctx,
			"SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'").Scan(&waiting)
		return len(reserved) > 0 || (err == nil && waiting > 0)
	}, 10*time.Second, 10*time.Millisecond, "Reserve neither answered nor waited")
	require.Len(t, reserved, 0, "Reserve answered while the change of node was not committed")

	require.NoError(t, change.Commit())

	select {
	case err := <-reserved:
		assert.ErrorIs(t, err, lightning.ErrNodeForbidden)
	case <-ctx.Done():
		require.FailNow(t, "Reserve still waits after the change of node")
	}
	assert.Zero(t, credentialRows(t, db, alice))
}

// 2 replicas reserving at once get the same root key.
func TestMacaroonStore_ConcurrentReservationsShareTheRootKey(t *testing.T) {
	store, alice, _ := macaroonStore(t)
	const callers = 8
	keys := make([]uint64, callers)
	errs := make([]error, callers)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range callers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			credential, err := store.Reserve(context.Background(), alice, "lnd-1")
			keys[i], errs[i] = credential.RootKeyID, err
		}()
	}
	close(start)
	wg.Wait()

	for i := range callers {
		require.NoError(t, errs[i])
		assert.Equal(t, keys[0], keys[i])
	}
}
