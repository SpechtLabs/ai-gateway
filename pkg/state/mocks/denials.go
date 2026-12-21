package mocks

import (
	"context"
	"slices"
	"strconv"
	"sync"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// Denials holds refusals in memory.
type Denials struct {
	// Problem fails every method, if set.
	Problem humane.Error

	mutex   sync.Mutex
	next    int
	waiting []state.KeptDenial
}

var _ state.Denials = (*Denials)(nil)

// KeepDenial implements state.Denials.
func (refusals *Denials) KeepDenial(_ context.Context, refusal state.Denial) humane.Error {
	refusals.mutex.Lock()
	defer refusals.mutex.Unlock()

	if refusals.Problem != nil {
		return refusals.Problem
	}

	refusals.next++
	refusals.waiting = append(refusals.waiting, state.KeptDenial{ID: strconv.Itoa(refusals.next), Denial: refusal})

	return nil
}

// WaitingDenials implements state.Denials.
func (refusals *Denials) WaitingDenials(_ context.Context, count int64) ([]state.KeptDenial, humane.Error) {
	refusals.mutex.Lock()
	defer refusals.mutex.Unlock()

	return slices.Clone(refusals.waiting[:min(int(count), len(refusals.waiting))]), refusals.Problem
}

// ForgetDenials implements state.Denials.
func (refusals *Denials) ForgetDenials(_ context.Context, identifiers []string) humane.Error {
	refusals.mutex.Lock()
	defer refusals.mutex.Unlock()

	refusals.waiting = slices.DeleteFunc(refusals.waiting, func(kept state.KeptDenial) bool { return slices.Contains(identifiers, kept.ID) })

	return refusals.Problem
}
