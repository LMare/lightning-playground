package miner_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/Lmare/lightning-playground/sidecar/miner"
	"github.com/stretchr/testify/assert"
)

const (
	testInterval = 40 * time.Millisecond
	shortWait    = testInterval / 2
	longWait     = 3 * time.Second
)

// step is one scripted outcome of a fake BlockGenerator/Announcer call.
type step struct {
	block miner.Block
	err   error
}

// fakeGenerator returns its steps in order, repeating the last one, and signals every call on a
// channel so the test can wait for ticks without sleeping on the clock.
type fakeGenerator struct {
	mu    sync.Mutex
	steps []step
	idx   int
	calls chan struct{}
}

func newFakeGenerator(steps ...step) *fakeGenerator {
	return &fakeGenerator{steps: steps, calls: make(chan struct{}, 16)}
}

func (f *fakeGenerator) Generate(ctx context.Context) (miner.Block, error) {
	f.mu.Lock()
	var s step
	if len(f.steps) > 0 {
		i := f.idx
		if i >= len(f.steps) {
			i = len(f.steps) - 1
		}
		s = f.steps[i]
		f.idx++
	}
	f.mu.Unlock()
	f.calls <- struct{}{}
	return s.block, s.err
}

// fakeAnnouncer records every announced block and can be scripted to fail on given calls.
type fakeAnnouncer struct {
	mu    sync.Mutex
	errs  []error
	idx   int
	calls chan miner.Block
}

func newFakeAnnouncer(errs ...error) *fakeAnnouncer {
	return &fakeAnnouncer{errs: errs, calls: make(chan miner.Block, 16)}
}

func (f *fakeAnnouncer) Announce(b miner.Block) error {
	f.mu.Lock()
	var err error
	if len(f.errs) > 0 {
		i := f.idx
		if i >= len(f.errs) {
			i = len(f.errs) - 1
		}
		err = f.errs[i]
		f.idx++
	}
	f.mu.Unlock()
	f.calls <- b
	return err
}

func runAsync(ctx context.Context, interval time.Duration, gen miner.BlockGenerator, ann miner.Announcer) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		miner.Run(ctx, interval, gen, ann)
		close(done)
	}()
	return done
}

func waitTick(t *testing.T, calls <-chan struct{}, timeout time.Duration) {
	t.Helper()
	select {
	case <-calls:
	case <-time.After(timeout):
		t.Fatal("timed out waiting for Generate to be called")
	}
}

func waitAnnounce(t *testing.T, calls <-chan miner.Block, timeout time.Duration) miner.Block {
	t.Helper()
	select {
	case b := <-calls:
		return b
	case <-time.After(timeout):
		t.Fatal("timed out waiting for Announce to be called")
		return miner.Block{}
	}
}

func assertNoTick(t *testing.T, calls <-chan struct{}, within time.Duration) {
	t.Helper()
	select {
	case <-calls:
		t.Fatal("Generate was called too early")
	case <-time.After(within):
	}
}

func assertNoAnnounce(t *testing.T, calls <-chan miner.Block, within time.Duration) {
	t.Helper()
	select {
	case b := <-calls:
		t.Fatalf("unexpected Announce(%+v)", b)
	case <-time.After(within):
	}
}

func assertStops(t *testing.T, done <-chan struct{}, timeout time.Duration) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(timeout):
		t.Fatal("Run did not return after its context was cancelled")
	}
}

// case 2: nothing is mined before the first interval; each tick then mines one block and
// announces that block's height and hash.
func TestRun_FirstBlockComesAfterOneInterval(t *testing.T) {
	gen := newFakeGenerator(
		step{block: miner.Block{Height: 101, Hash: "h101"}},
		step{block: miner.Block{Height: 102, Hash: "h102"}},
	)
	ann := newFakeAnnouncer()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := runAsync(ctx, testInterval, gen, ann)

	assertNoTick(t, gen.calls, shortWait)

	waitTick(t, gen.calls, longWait)
	assert.Equal(t, miner.Block{Height: 101, Hash: "h101"}, waitAnnounce(t, ann.calls, longWait))

	waitTick(t, gen.calls, longWait)
	assert.Equal(t, miner.Block{Height: 102, Hash: "h102"}, waitAnnounce(t, ann.calls, longWait))

	cancel()
	assertStops(t, done, longWait)
}

// case 3: when Generate fails, nothing is announced for that tick, and the next tick mines again.
func TestRun_GenerateErrorSkipsAnnounceButLoopContinues(t *testing.T) {
	gen := newFakeGenerator(
		step{err: errors.New("btcd unreachable")},
		step{block: miner.Block{Height: 55, Hash: "h55"}},
	)
	ann := newFakeAnnouncer()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := runAsync(ctx, testInterval, gen, ann)

	waitTick(t, gen.calls, longWait)
	assertNoAnnounce(t, ann.calls, testInterval)

	waitTick(t, gen.calls, longWait)
	assert.Equal(t, miner.Block{Height: 55, Hash: "h55"}, waitAnnounce(t, ann.calls, longWait))

	cancel()
	assertStops(t, done, longWait)
}

// case 4: when Announce fails, the next tick still mines and announces.
func TestRun_AnnounceErrorDoesNotStopTheLoop(t *testing.T) {
	gen := newFakeGenerator(
		step{block: miner.Block{Height: 7, Hash: "h7"}},
		step{block: miner.Block{Height: 8, Hash: "h8"}},
	)
	ann := newFakeAnnouncer(errors.New("nats down"))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := runAsync(ctx, testInterval, gen, ann)

	waitTick(t, gen.calls, longWait)
	assert.Equal(t, miner.Block{Height: 7, Hash: "h7"}, waitAnnounce(t, ann.calls, longWait))

	waitTick(t, gen.calls, longWait)
	assert.Equal(t, miner.Block{Height: 8, Hash: "h8"}, waitAnnounce(t, ann.calls, longWait))

	cancel()
	assertStops(t, done, longWait)
}

// case 5: cancelling the context makes Run return, and no more blocks are mined afterwards.
func TestRun_ContextCancellationStopsMining(t *testing.T) {
	gen := newFakeGenerator(step{block: miner.Block{Height: 1, Hash: "h1"}})
	ann := newFakeAnnouncer()
	ctx, cancel := context.WithCancel(context.Background())
	done := runAsync(ctx, testInterval, gen, ann)

	waitTick(t, gen.calls, longWait)
	waitAnnounce(t, ann.calls, longWait)

	cancel()
	assertStops(t, done, longWait)

	assertNoTick(t, gen.calls, 3*testInterval)
}
