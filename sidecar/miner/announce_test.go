package miner_test

import (
	"context"
	"testing"

	"github.com/Lmare/lightning-playground/sidecar/miner"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// case 10: with an empty NATS_URL, LoadConfig keeps NATSURL empty (the call site then picks the
// no-op announcer). Mining still happens, and the no-op announcer never touches the network or
// panics.
func TestNoopAnnouncer_MiningStillHappensWithoutNATS(t *testing.T) {
	cfg, err := miner.LoadConfig(fakeGetenv(nil))
	require.NoError(t, err)
	require.Empty(t, cfg.NATSURL, "no NATS_URL means the no-op announcer is used")

	var ann miner.NoopAnnouncer
	assert.NotPanics(t, func() {
		assert.NoError(t, ann.Announce(miner.Block{Height: 1, Hash: "h1"}))
	})

	gen := newFakeGenerator(step{block: miner.Block{Height: 9, Hash: "h9"}})
	ctx, cancel := context.WithCancel(context.Background())
	done := runAsync(ctx, testInterval, gen, ann)

	waitTick(t, gen.calls, longWait)

	cancel()
	assertStops(t, done, longWait)
}
