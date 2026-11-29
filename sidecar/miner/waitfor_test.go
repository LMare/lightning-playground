package miner_test

import (
	"context"
	"fmt"
	"log"
	"testing"
	"time"

	"github.com/Lmare/lightning-playground/sidecar/miner"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// users-admin review 1b, F3: the miner waits for a btcd that starts after it, or the bootstrap
// would be skipped.

func TestWaitFor_RetriesUntilReady(t *testing.T) {
	logs := &lockedBuffer{}
	previous := log.Writer()
	log.SetOutput(logs)
	t.Cleanup(func() { log.SetOutput(previous) })
	ctx, cancel := context.WithTimeout(context.Background(), longWait)
	defer cancel()
	attempts := 0

	ready := miner.WaitFor(ctx, "btcd", time.Millisecond, func(context.Context) error {
		attempts++
		if attempts < 4 {
			return fmt.Errorf("not-ready-%d", attempts)
		}
		return nil
	})

	assert.True(t, ready)
	assert.Equal(t, 4, attempts, "it stops at the first success")
	assert.Contains(t, logs.String(), "not-ready-1", "the reason of the wait is logged")
	assert.NotContains(t, logs.String(), "not-ready-2", "once")
}

func TestWaitFor_StopsWhenTheContextEnds(t *testing.T) {
	t.Run("already ended", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		ready := miner.WaitFor(ctx, "btcd", time.Millisecond, func(context.Context) error {
			assert.Fail(t, "nothing is probed once the context ended")
			return nil
		})

		assert.False(t, ready)
	})

	t.Run("while waiting for the next attempt", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		probed := make(chan struct{}, 1)
		result := make(chan bool, 1)
		go func() {
			result <- miner.WaitFor(ctx, "btcd", time.Hour, func(context.Context) error {
				probed <- struct{}{}
				return fmt.Errorf("down")
			})
		}()

		select {
		case <-probed:
		case <-time.After(longWait):
			require.FailNow(t, "btcd was not probed")
		}
		cancel()

		select {
		case ready := <-result:
			assert.False(t, ready)
		case <-time.After(longWait):
			require.FailNow(t, "WaitFor does not stop with its context")
		}
	})
}
