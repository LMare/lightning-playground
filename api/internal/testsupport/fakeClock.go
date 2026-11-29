package testsupport

import (
	"sync"
	"time"

	"github.com/Lmare/lightning-playground/api/internal/business/account/port"
)

// FakeClock is a port.Clock that only moves when told to.
type FakeClock struct {
	mu  sync.Mutex
	now time.Time
}

// NewFakeClock builds a clock set at the current time.
func NewFakeClock() *FakeClock { return &FakeClock{now: time.Now()} }

// Now returns the time of the clock.
func (c *FakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

// Advance moves the clock forward.
func (c *FakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

var _ port.Clock = (*FakeClock)(nil)
