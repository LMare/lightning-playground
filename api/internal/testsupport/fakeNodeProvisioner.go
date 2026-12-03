package testsupport

import (
	"context"
	"fmt"
	"sync"

	"github.com/Lmare/lightning-playground/api/internal/business/account/domain"
	"github.com/Lmare/lightning-playground/api/internal/business/account/port"
)

// FakeNodeProvisioner is a platform running a number of nodes (lnd-0..lnd-(n-1)). AddNode models
// the compare-and-set of the real adapters. It is safe for concurrent use.
type FakeNodeProvisioner struct {
	mu           sync.Mutex
	count        int
	requestedErr error
	addErr       error
	addCalls     []int
	calls        int
}

var _ port.NodeProvisioner = (*FakeNodeProvisioner)(nil)

// NewFakeNodeProvisioner runs no node.
func NewFakeNodeProvisioner() *FakeNodeProvisioner { return &FakeNodeProvisioner{} }

// SetCount sets the number of nodes the platform runs.
func (f *FakeNodeProvisioner) SetCount(n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.count = n
}

// Count is the number of nodes the platform runs.
func (f *FakeNodeProvisioner) Count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.count
}

// SetRequestedError makes Requested fail with err.
func (f *FakeNodeProvisioner) SetRequestedError(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requestedErr = err
}

// SetAddError makes AddNode fail with err, the count unchanged.
func (f *FakeNodeProvisioner) SetAddError(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.addErr = err
}

// AddCalls is the `seen` of every AddNode call, refused ones included.
func (f *FakeNodeProvisioner) AddCalls() []int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]int(nil), f.addCalls...)
}

// Calls is the number of Requested and AddNode calls.
func (f *FakeNodeProvisioner) Calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func (f *FakeNodeProvisioner) Requested(context.Context) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.requestedErr != nil {
		return nil, f.requestedErr
	}
	ids := make([]string, 0, f.count)
	for i := 0; i < f.count; i++ {
		ids = append(ids, fmt.Sprintf("lnd-%d", i))
	}
	return ids, nil
}

func (f *FakeNodeProvisioner) AddNode(_ context.Context, seen int) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.addCalls = append(f.addCalls, seen)
	if f.addErr != nil {
		return "", f.addErr
	}
	if seen != f.count {
		return "", domain.ErrProvisioningConflict
	}
	f.count++
	return fmt.Sprintf("lnd-%d", seen), nil
}
