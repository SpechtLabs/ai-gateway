package mocks

import (
	"context"
	"sync"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/mcp/issuer"
)

var _ issuer.Values = (*Values)(nil)

// Values keeps values in memory until their time is over, the way the
// shared state does.
type Values struct {
	// Problem is returned by every method, if set.
	Problem humane.Error

	// Clock tells the time.
	Clock func() time.Time

	mutex  sync.Mutex
	values map[string]kept
}

type kept struct {
	value []byte
	until time.Time
}

// NewValues returns an empty store.
func NewValues(clock func() time.Time) *Values {
	return &Values{Clock: clock, values: map[string]kept{}}
}

// Put implements issuer.Values.
func (values *Values) Put(_ context.Context, key string, value []byte, keep time.Duration) humane.Error {
	values.mutex.Lock()
	defer values.mutex.Unlock()

	if values.Problem != nil {
		return values.Problem
	}

	values.values[key] = kept{value: value, until: values.Clock().Add(keep)}

	return nil
}

// Take implements issuer.Values.
func (values *Values) Take(_ context.Context, key string, remove bool) ([]byte, humane.Error) {
	values.mutex.Lock()
	defer values.mutex.Unlock()

	if values.Problem != nil {
		return nil, values.Problem
	}

	found, exists := values.values[key]
	if !exists || !values.Clock().Before(found.until) {
		return nil, nil
	}

	if remove {
		delete(values.values, key)
	}

	return found.value, nil
}

// Fail makes every method fail, or work again with nil.
func (values *Values) Fail(problem humane.Error) {
	values.mutex.Lock()
	defer values.mutex.Unlock()

	values.Problem = problem
}
