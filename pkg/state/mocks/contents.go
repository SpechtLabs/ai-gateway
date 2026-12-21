package mocks

import (
	"context"
	"slices"
	"strconv"
	"sync"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// Contents holds content in memory.
type Contents struct {
	// Problem fails every method, if set.
	Problem humane.Error

	mutex   sync.Mutex
	next    int
	waiting []state.Kept
}

var _ state.Contents = (*Contents)(nil)

// Keep implements state.Contents.
func (contents *Contents) Keep(_ context.Context, content state.Content) humane.Error {
	contents.mutex.Lock()
	defer contents.mutex.Unlock()

	if contents.Problem != nil {
		return contents.Problem
	}

	contents.next++
	contents.waiting = append(contents.waiting, state.Kept{ID: strconv.Itoa(contents.next), Content: content})

	return nil
}

// Waiting implements state.Contents.
func (contents *Contents) Waiting(_ context.Context, count int64) ([]state.Kept, humane.Error) {
	contents.mutex.Lock()
	defer contents.mutex.Unlock()

	return slices.Clone(contents.waiting[:min(int(count), len(contents.waiting))]), contents.Problem
}

// Forget implements state.Contents.
func (contents *Contents) Forget(_ context.Context, identifiers []string) humane.Error {
	contents.mutex.Lock()
	defer contents.mutex.Unlock()

	contents.waiting = slices.DeleteFunc(contents.waiting, func(kept state.Kept) bool { return slices.Contains(identifiers, kept.ID) })

	return contents.Problem
}
