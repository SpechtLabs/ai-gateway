package mocks

import (
	"context"
	"slices"
	"strconv"
	"sync"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// Calls holds the records of tool calls in memory.
type Calls struct {
	// Problem fails every method, if set.
	Problem humane.Error

	mutex   sync.Mutex
	next    int
	waiting []state.KeptCall
}

var _ state.Calls = (*Calls)(nil)

// KeepCall implements state.Calls.
func (calls *Calls) KeepCall(_ context.Context, call state.ToolCall) humane.Error {
	calls.mutex.Lock()
	defer calls.mutex.Unlock()

	if calls.Problem != nil {
		return calls.Problem
	}

	calls.next++
	calls.waiting = append(calls.waiting, state.KeptCall{ID: strconv.Itoa(calls.next), Call: call})

	return nil
}

// WaitingCalls implements state.Calls.
func (calls *Calls) WaitingCalls(_ context.Context, count int64) ([]state.KeptCall, humane.Error) {
	calls.mutex.Lock()
	defer calls.mutex.Unlock()

	return slices.Clone(calls.waiting[:min(int(count), len(calls.waiting))]), calls.Problem
}

// ForgetCalls implements state.Calls.
func (calls *Calls) ForgetCalls(_ context.Context, identifiers []string) humane.Error {
	calls.mutex.Lock()
	defer calls.mutex.Unlock()

	calls.waiting = slices.DeleteFunc(calls.waiting, func(kept state.KeptCall) bool { return slices.Contains(identifiers, kept.ID) })

	return calls.Problem
}
