// Package mocks holds a hand-written provider for tests.
package mocks

import (
	"context"
	"sync"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/provider"
)

// Provider records calls and answers with CallFunc.
type Provider struct {
	// CallFunc answers every call.
	CallFunc func(ctx context.Context, call provider.Call) (*provider.Response, humane.Error)

	mutex sync.Mutex
	calls []provider.Call
}

var _ provider.Provider = (*Provider)(nil)

// Call implements provider.Provider.
func (mock *Provider) Call(ctx context.Context, call provider.Call) (*provider.Response, humane.Error) {
	mock.mutex.Lock()
	mock.calls = append(mock.calls, call)
	mock.mutex.Unlock()

	return mock.CallFunc(ctx, call)
}

// Calls returns the calls so far.
func (mock *Provider) Calls() []provider.Call {
	mock.mutex.Lock()
	defer mock.mutex.Unlock()

	return append([]provider.Call(nil), mock.calls...)
}
