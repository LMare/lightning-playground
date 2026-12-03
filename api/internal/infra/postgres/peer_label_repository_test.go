package postgres_test

import (
	"context"
	"strings"
	"testing"

	lightning "github.com/Lmare/lightning-playground/api/internal/business/lightning/domain"
	"github.com/Lmare/lightning-playground/api/internal/business/lightning/port"
	"github.com/Lmare/lightning-playground/api/internal/infra/postgres"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// users-admin phase 2: peer_labels, shared by the api instances.
func TestPeerLabelRepository_SavesReplacesAndDeletes(t *testing.T) {
	ctx := context.Background()
	db := newDatabase(t)
	var repo port.PeerLabelRepository = postgres.NewPostgresPeerLabelRepository(db)
	first := lightning.PeerPubKey("02" + strings.Repeat("ab", 32))
	second := lightning.PeerPubKey("03" + strings.Repeat("cd", 32))
	all := func() []lightning.PeerLabel {
		t.Helper()
		labels, err := repo.FindAll(ctx)
		require.NoError(t, err)
		return labels
	}

	assert.Empty(t, all())

	longest := strings.Repeat("é", 64)
	require.NoError(t, repo.Save(ctx, lightning.PeerLabel{PubKey: first, Label: "Alice's \"node\""}))
	require.NoError(t, repo.Save(ctx, lightning.PeerLabel{PubKey: second, Label: longest}))

	assert.ElementsMatch(t, []lightning.PeerLabel{{PubKey: first, Label: "Alice's \"node\""}, {PubKey: second, Label: longest}}, all())

	require.NoError(t, repo.Save(ctx, lightning.PeerLabel{PubKey: first, Label: "Carol"}))

	assert.ElementsMatch(t, []lightning.PeerLabel{{PubKey: first, Label: "Carol"}, {PubKey: second, Label: longest}}, all())
	// another instance of the api reads the same labels
	other, err := postgres.NewPostgresPeerLabelRepository(db).FindAll(ctx)
	require.NoError(t, err)
	assert.ElementsMatch(t, all(), other)

	require.NoError(t, repo.Delete(ctx, first))
	assert.Equal(t, []lightning.PeerLabel{{PubKey: second, Label: longest}}, all())

	require.NoError(t, repo.Delete(ctx, first), "deleting an unknown key is not an error")
	assert.Len(t, all(), 1)
}
