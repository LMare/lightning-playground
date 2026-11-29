package miner

import (
	"context"
	"log"
	"time"
)

// Run mines one block every interval and announces it, until ctx is cancelled. The first block
// comes after one full interval, not at start, so that a restart loop cannot mine a burst. Each
// Generate or Announce error is logged and the loop goes on; Announce is only called after a
// successful Generate.
//
// With interval <= 0, mining is disabled: Run logs it once and waits for ctx to be cancelled
// instead of returning immediately, because a regular container that exits would be restarted in
// a loop.
func Run(ctx context.Context, interval time.Duration, gen BlockGenerator, ann Announcer) {
	if interval <= 0 {
		log.Println("[miner] auto-mining disabled (MINER_INTERVAL=0)")
		<-ctx.Done()
		return
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			block, err := gen.Generate(ctx)
			if err != nil {
				log.Printf("[miner] failed to mine a block: %v", err)
				continue
			}
			if err := ann.Announce(block); err != nil {
				log.Printf("[miner] failed to announce block #%d (%s): %v", block.Height, block.Hash, err)
			}
		}
	}
}
