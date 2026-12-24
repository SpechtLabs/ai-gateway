package mocks

import (
	"context"
	"sync"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/state"
)

var _ state.Tally = (*Tally)(nil)

// Tally counts in memory. It is safe for concurrent use.
type Tally struct {
	// Failure is returned by every call, if set.
	Failure humane.Error

	mutex  sync.Mutex
	counts map[string]int64
}

// Hit implements state.Tally.
func (tally *Tally) Hit(_ context.Context, key string, _ time.Duration) (int64, humane.Error) {
	tally.mutex.Lock()
	defer tally.mutex.Unlock()

	if tally.Failure != nil {
		return 0, tally.Failure
	}

	if tally.counts == nil {
		tally.counts = map[string]int64{}
	}

	tally.counts[key]++

	return tally.counts[key], nil
}

// Keys returns the keys that were hit.
func (tally *Tally) Keys() []string {
	tally.mutex.Lock()
	defer tally.mutex.Unlock()

	keys := make([]string, 0, len(tally.counts))
	for key := range tally.counts {
		keys = append(keys, key)
	}

	return keys
}
