package miner

import (
	"context"
	"log"
	"time"
)

// bootstrapBatch is how many blocks one generate call of the bootstrap asks for, small enough to
// be mined well within the RPC timeout.
const bootstrapBatch = 100

// Node is the btcd the miner works on. RPCClient is the production implementation.
type Node interface {
	BlockGenerator
	// BlockCount returns the height of the chain.
	BlockCount(ctx context.Context) (int64, error)
	// GenerateBlocks mines count blocks.
	GenerateBlocks(ctx context.Context, count int64) error
}

// Start brings the chain up to cfg.BootstrapHeight, then mines periodically (Run). The blocks of
// the bootstrap are not announced.
func Start(ctx context.Context, cfg Config, node Node, ann Announcer) {
	bootstrap(ctx, cfg.BootstrapHeight, node)
	Run(ctx, cfg.Interval, node, ann)
}

// bootstrap mines the blocks missing to reach the target height, in batches. It goes by the height
// of the chain, so that a restart never over-mines. A target of 0 disables it. An error is logged
// and ends the bootstrap: a restart resumes it.
func bootstrap(ctx context.Context, target int64, node Node) {
	if target <= 0 {
		return
	}
	height, err := node.BlockCount(ctx)
	if err != nil {
		log.Printf("[miner] bootstrap skipped, cannot read the chain height: %v", err)
		return
	}
	if height >= target {
		return
	}

	missing := target - height
	log.Printf("[miner] bootstrap: mining %d blocks to reach height %d", missing, target)
	for height < target {
		if ctx.Err() != nil {
			return
		}
		count := min(bootstrapBatch, target-height)
		if err := node.GenerateBlocks(ctx, count); err != nil {
			log.Printf("[miner] bootstrap stopped at height %d of %d: %v", height, target, err)
			return
		}
		height += count
	}
	log.Printf("[miner] bootstrap done: mined %d blocks, chain at height %d", missing, height)
}

// WaitFor calls ready every retry until it succeeds, for what is still starting next to the miner
// (the certificate of btcd, then its RPC server). It logs the first failure only, and returns
// false when ctx ends first.
func WaitFor(ctx context.Context, what string, retry time.Duration, ready func(context.Context) error) bool {
	for attempt := 1; ; attempt++ {
		if ctx.Err() != nil {
			return false
		}
		err := ready(ctx)
		if err == nil {
			return true
		}
		if attempt == 1 {
			log.Printf("[miner] waiting for %s: %v", what, err)
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(retry):
		}
	}
}
