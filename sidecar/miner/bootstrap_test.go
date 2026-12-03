package miner_test

import (
	"bytes"
	"context"
	"errors"
	"log"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/Lmare/lightning-playground/sidecar/miner"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// users-admin case 37: at start the miner brings a young chain up to MINER_BOOTSTRAP_HEIGHT.

// fakeNode is a btcd at a given height. It records, in order, the bursts it is asked for
// ("burst") and the single blocks of the periodic loop ("tick").
type fakeNode struct {
	mu          sync.Mutex
	height      int64
	countErr    error
	generateErr error
	// firstBurstTakes lets a ticker running during the burst show up.
	firstBurstTakes time.Duration
	events          []string
	bursts          []int64
	ticks           chan miner.Block
}

func newFakeNode(height int64) *fakeNode {
	return &fakeNode{height: height, ticks: make(chan miner.Block, 64)}
}

func (n *fakeNode) BlockCount(context.Context) (int64, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.countErr != nil {
		return 0, n.countErr
	}
	return n.height, nil
}

func (n *fakeNode) GenerateBlocks(_ context.Context, count int64) error {
	n.mu.Lock()
	n.events = append(n.events, "burst")
	n.bursts = append(n.bursts, count)
	wait := n.firstBurstTakes
	n.firstBurstTakes = 0
	err := n.generateErr
	n.mu.Unlock()

	time.Sleep(wait)
	if err != nil {
		return err
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	n.height += count
	return nil
}

func (n *fakeNode) Generate(context.Context) (miner.Block, error) {
	n.mu.Lock()
	n.events = append(n.events, "tick")
	n.height++
	block := miner.Block{Height: n.height, Hash: "tick"}
	n.mu.Unlock()
	select {
	case n.ticks <- block:
	default:
	}
	return block, nil
}

func (n *fakeNode) recorded() (events []string, bursts []int64) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]string(nil), n.events...), append([]int64(nil), n.bursts...)
}

var _ miner.Node = (*fakeNode)(nil)

func startAsync(ctx context.Context, cfg miner.Config, node miner.Node, ann miner.Announcer) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		miner.Start(ctx, cfg, node, ann)
		close(done)
	}()
	return done
}

func waitBlock(t *testing.T, ticks <-chan miner.Block) miner.Block {
	t.Helper()
	select {
	case b := <-ticks:
		return b
	case <-time.After(longWait):
		require.FailNow(t, "the periodic loop did not start")
		return miner.Block{}
	}
}

func total(bursts []int64) (sum int64) {
	for _, n := range bursts {
		sum += n
	}
	return sum
}

// A chain below the target gets exactly the missing blocks, in batches, before the periodic loop,
// and none of them is announced.
func TestStart_MinesTheMissingBlocksBeforeTheLoop(t *testing.T) {
	const target = 1500
	for name, height := range map[string]int64{"new chain": 0, "partly mined": 1200, "one block short": 1499} {
		t.Run(name, func(t *testing.T) {
			node := newFakeNode(height)
			node.firstBurstTakes = 3 * testInterval
			ann := newFakeAnnouncer()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := startAsync(ctx, miner.Config{Interval: testInterval, BootstrapHeight: target}, node, ann)

			block := waitBlock(t, node.ticks)
			announced := waitAnnounce(t, ann.calls, longWait)
			cancel()
			assertStops(t, done, longWait)

			assert.Equal(t, int64(target+1), block.Height, "the first periodic block follows the target")
			assert.Equal(t, block, announced, "nothing is announced during the burst")
			events, bursts := node.recorded()
			require.NotEmpty(t, bursts)
			assert.Equal(t, int64(target)-height, total(bursts))
			for i, n := range bursts {
				assert.Positive(t, n, "batch %d", i)
				assert.Equal(t, "burst", events[i], "the whole burst comes before the loop")
			}
			if height == 0 {
				assert.Greater(t, len(bursts), 1, "a long burst is cut into batches")
			}
		})
	}
}

// Idempotent by height: a restart never over-mines, and 0 disables the bootstrap.
func TestStart_NoBurstWhenThereIsNothingToCatchUp(t *testing.T) {
	for name, c := range map[string]struct{ height, target int64 }{
		"at the target":    {1500, 1500},
		"above the target": {2000, 1500},
		"disabled":         {0, 0},
	} {
		t.Run(name, func(t *testing.T) {
			node := newFakeNode(c.height)
			ann := newFakeAnnouncer()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := startAsync(ctx, miner.Config{Interval: testInterval, BootstrapHeight: c.target}, node, ann)

			block := waitBlock(t, node.ticks)
			assert.Equal(t, block, waitAnnounce(t, ann.calls, longWait))
			cancel()
			assertStops(t, done, longWait)

			_, bursts := node.recorded()
			assert.Empty(t, bursts)
		})
	}
}

// lockedBuffer collects the log lines of the miner's goroutine.
type lockedBuffer struct {
	mu  sync.Mutex
	out bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.out.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.out.String()
}

// A failing bootstrap is logged and the periodic loop starts anyway.
func TestStart_BootstrapErrorsAreLoggedAndTheLoopStarts(t *testing.T) {
	for name, c := range map[string]struct {
		countErr, generateErr error
	}{
		"height unreadable": {countErr: errors.New("btcd-count-failure")},
		"burst fails":       {generateErr: errors.New("btcd-generate-failure")},
	} {
		t.Run(name, func(t *testing.T) {
			logs := &lockedBuffer{}
			previous := log.Writer()
			log.SetOutput(logs)
			t.Cleanup(func() { log.SetOutput(previous) })
			node := newFakeNode(10)
			node.countErr, node.generateErr = c.countErr, c.generateErr
			ann := newFakeAnnouncer()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := startAsync(ctx, miner.Config{Interval: testInterval, BootstrapHeight: 1500}, node, ann)

			block := waitBlock(t, node.ticks)
			assert.Equal(t, block, waitAnnounce(t, ann.calls, longWait))
			cancel()
			assertStops(t, done, longWait)

			expected := errors.Join(c.countErr, c.generateErr)
			assert.Contains(t, logs.String(), expected.Error())
			if c.countErr != nil {
				_, bursts := node.recorded()
				assert.Empty(t, bursts, "nothing is mined blind: the height is unknown")
			}
		})
	}
}

// The bootstrap does not depend on the periodic mining, and the sidecar keeps running after it.
func TestStart_BootstrapsWithPeriodicMiningDisabled(t *testing.T) {
	node := newFakeNode(0)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := startAsync(ctx, miner.Config{Interval: 0, BootstrapHeight: 10}, node, newFakeAnnouncer())

	require.Eventually(t, func() bool {
		_, bursts := node.recorded()
		return total(bursts) == 10
	}, longWait, 5*time.Millisecond)
	select {
	case <-done:
		require.FailNow(t, "Start returned while its context is alive")
	case <-time.After(3 * testInterval):
	}
	cancel()
	assertStops(t, done, longWait)

	events, bursts := node.recorded()
	assert.Equal(t, int64(10), total(bursts))
	assert.NotContains(t, events, "tick")
}

func TestLoadConfig_BootstrapHeight(t *testing.T) {
	for value, want := range map[string]int64{"1500": 1500, "0": 0, "": 0} {
		cfg, err := miner.LoadConfig(fakeGetenv(map[string]string{"MINER_BOOTSTRAP_HEIGHT": value}))
		require.NoError(t, err, "%q", value)
		assert.Equal(t, want, cfg.BootstrapHeight, "%q", value)
	}

	unset, err := miner.LoadConfig(fakeGetenv(nil))
	require.NoError(t, err)
	assert.Zero(t, unset.BootstrapHeight, "unset disables the bootstrap")

	for _, value := range []string{"-1", "1.5", "many"} {
		_, err := miner.LoadConfig(fakeGetenv(map[string]string{"MINER_BOOTSTRAP_HEIGHT": value}))
		assert.Error(t, err, "%q", value)
	}
}

func TestRPCClient_BlockCountAndGenerateBlocks(t *testing.T) {
	var mu sync.Mutex
	var calls []rpcCall
	srv := newBtcdMock(&calls, &mu, func(w http.ResponseWriter, call rpcCall) {
		if call.Method == "getblockcount" {
			writeRPCResponse(w, nil, 1234, nil)
			return
		}
		writeRPCResponse(w, nil, []string{"a", "b", "c"}, nil)
	})
	defer srv.Close()
	client, err := miner.NewRPCClient(cfgFor(srv, writeCertFile(t, srv)))
	require.NoError(t, err)
	var node miner.Node = client

	height, err := node.BlockCount(context.Background())
	require.NoError(t, err)
	assert.Equal(t, int64(1234), height)
	require.NoError(t, node.GenerateBlocks(context.Background(), 3))

	mu.Lock()
	defer mu.Unlock()
	require.Len(t, calls, 2)
	assert.Equal(t, "getblockcount", calls[0].Method)
	assert.JSONEq(t, "[]", paramsJSON(t, calls[0].Params), "btcd rejects a request without a params array")
	assert.Equal(t, "generate", calls[1].Method)
	assert.JSONEq(t, "[3]", paramsJSON(t, calls[1].Params))
}

// A failed call is never mistaken for an empty chain or a mined batch.
func TestRPCClient_BlockCountAndGenerateBlocksErrors(t *testing.T) {
	var mu sync.Mutex
	var calls []rpcCall
	srv := newBtcdMock(&calls, &mu, func(w http.ResponseWriter, call rpcCall) {
		writeRPCResponse(w, nil, nil, map[string]any{"code": -1, "message": "boom, " + rpcPass})
	})
	defer srv.Close()
	client, err := miner.NewRPCClient(cfgFor(srv, writeCertFile(t, srv)))
	require.NoError(t, err)

	_, err = client.BlockCount(context.Background())
	require.Error(t, err)
	assert.NotContains(t, err.Error(), rpcPass)

	err = client.GenerateBlocks(context.Background(), 3)
	require.Error(t, err)
	assert.NotContains(t, err.Error(), rpcPass)
}
