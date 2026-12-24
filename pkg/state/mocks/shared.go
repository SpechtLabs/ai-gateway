package mocks

import (
	"bytes"
	"context"
	"sync"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/state"
)

var _ state.Shared = (*Shared)(nil)

// Shared keeps values in memory. It is safe for concurrent use.
type Shared struct {
	// Failure is returned by every call, if set.
	Failure humane.Error

	mutex    sync.Mutex
	values   map[string][]byte
	extended map[string]int
}

// Take implements state.Shared.
func (shared *Shared) Take(_ context.Context, key string, remove bool) ([]byte, humane.Error) {
	shared.mutex.Lock()
	defer shared.mutex.Unlock()

	if shared.Failure != nil {
		return nil, shared.Failure
	}

	value := shared.values[key]
	if remove {
		delete(shared.values, key)
	}

	return value, nil
}

// PutNew implements state.Shared.
func (shared *Shared) PutNew(_ context.Context, key string, value []byte, _ time.Duration) ([]byte, humane.Error) {
	shared.mutex.Lock()
	defer shared.mutex.Unlock()

	if shared.Failure != nil {
		return nil, shared.Failure
	}

	if first, exists := shared.values[key]; exists {
		return first, nil
	}

	if shared.values == nil {
		shared.values = map[string][]byte{}
	}

	shared.values[key] = value

	return value, nil
}

// Extend implements state.Shared.
func (shared *Shared) Extend(_ context.Context, key string, _ time.Duration) humane.Error {
	shared.mutex.Lock()
	defer shared.mutex.Unlock()

	if shared.Failure != nil {
		return shared.Failure
	}

	if shared.extended == nil {
		shared.extended = map[string]int{}
	}

	shared.extended[key]++

	return nil
}

// Unset implements state.Shared.
func (shared *Shared) Unset(_ context.Context, key string, value []byte) humane.Error {
	shared.mutex.Lock()
	defer shared.mutex.Unlock()

	if shared.Failure != nil {
		return shared.Failure
	}

	if bytes.Equal(shared.values[key], value) {
		delete(shared.values, key)
	}

	return nil
}

// Len returns how many values are kept, and Extended how often any of
// them was kept for longer.
func (shared *Shared) Len() (values, extended int) {
	shared.mutex.Lock()
	defer shared.mutex.Unlock()

	for _, count := range shared.extended {
		extended += count
	}

	return len(shared.values), extended
}
