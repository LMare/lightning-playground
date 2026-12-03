package sidecar

import (
	"context"
	"fmt"
	"time"
)

// RetryOptions tunes Retry. Zero values give 1 s doubling up to 30 s, with a real sleep.
type RetryOptions struct {
	Initial time.Duration
	Max     time.Duration
	// Sleep waits between two attempts; tests inject a fake.
	Sleep func(time.Duration)
}

// Retry runs step until it succeeds or ctx is done, waiting Initial, then twice more each time,
// never more than Max. Each failure is logged with the step name. It returns the last error
// when ctx is done first.
func Retry(ctx context.Context, name string, step func() error, opts RetryOptions) error {
	if opts.Initial <= 0 {
		opts.Initial = time.Second
	}
	if opts.Max <= 0 {
		opts.Max = 30 * time.Second
	}
	sleep := opts.Sleep
	if sleep == nil {
		sleep = func(d time.Duration) {
			select {
			case <-time.After(d):
			case <-ctx.Done():
			}
		}
	}

	wait := opts.Initial
	for {
		err := step()
		if err == nil {
			return nil
		}
		fmt.Printf("[Sidecar : Retry] %s failed, retrying in %s: %v\n", name, wait, err)
		if ctx.Err() != nil {
			return fmt.Errorf("%s: %w (last error: %v)", name, ctx.Err(), err)
		}
		sleep(wait)
		if ctx.Err() != nil {
			return fmt.Errorf("%s: %w (last error: %v)", name, ctx.Err(), err)
		}
		wait *= 2
		if wait > opts.Max {
			wait = opts.Max
		}
	}
}
