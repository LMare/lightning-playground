package sidecar

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// new-user-node case 15
func TestRetry_BacksOffUntilTheStepSucceeds(t *testing.T) {
	var sleeps []time.Duration
	calls := 0
	opts := RetryOptions{Initial: time.Second, Max: 5 * time.Second, Sleep: func(d time.Duration) { sleeps = append(sleeps, d) }}

	err := Retry(context.Background(), "step", func() error {
		calls++
		if calls <= 5 {
			return errors.New("not yet")
		}
		return nil
	}, opts)

	require.NoError(t, err)
	assert.Equal(t, 6, calls, "it stops at the first success")
	assert.Equal(t, []time.Duration{1 * time.Second, 2 * time.Second, 4 * time.Second, 5 * time.Second, 5 * time.Second}, sleeps,
		"doubling waits, capped at Max")
}

// new-user-node case 15
func TestRetry_SucceedsAtOnceWithoutWaiting(t *testing.T) {
	slept := false
	opts := RetryOptions{Initial: time.Second, Max: time.Minute, Sleep: func(time.Duration) { slept = true }}

	err := Retry(context.Background(), "step", func() error { return nil }, opts)

	assert.NoError(t, err)
	assert.False(t, slept)
}

// new-user-node case 15
func TestRetry_StopsWhenTheContextIsDone(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	calls, sleeps := 0, 0
	opts := RetryOptions{Initial: time.Second, Max: time.Minute, Sleep: func(time.Duration) {
		sleeps++
		if sleeps == 3 {
			cancel()
		}
	}}

	err := Retry(ctx, "step", func() error {
		calls++
		return errors.New("never")
	}, opts)

	assert.Error(t, err)
	assert.LessOrEqual(t, calls, 4, "no more attempts once the context is done")
	assert.LessOrEqual(t, sleeps, 3)
}
