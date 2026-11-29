package postgres_test

import (
	"context"
	"sync"
	"testing"

	"github.com/Lmare/lightning-playground/api/internal/business/account/domain"
	lightning "github.com/Lmare/lightning-playground/api/internal/business/lightning/domain"
	lnd "github.com/Lmare/lightning-playground/api/internal/infra/grpc/lnd"
	"github.com/Lmare/lightning-playground/api/internal/infra/postgres"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// users-admin slice 1c: node_credentials, shared by the api instances.

// macaroonStore returns a store on a new database, and the ids of two accounts of it.
func macaroonStore(t *testing.T) (lnd.MacaroonStore, string, string) {
	t.Helper()
	db := newDatabase(t)
	accounts := postgres.NewPostgresAccountRepository(db)
	alice, err := accounts.Create(context.Background(), account("alice", "lnd-1", domain.RoleUser))
	require.NoError(t, err)
	bob, err := accounts.Create(context.Background(), account("bob", "lnd-2", domain.RoleUser))
	require.NoError(t, err)
	return postgres.NewPostgresMacaroonStore(db), alice.ID, bob.ID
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
