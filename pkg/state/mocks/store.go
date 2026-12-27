// Package mocks holds a hand-written, in-memory store for tests.
package mocks

import (
	"context"
	"slices"
	"sync"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// Store records what it is asked to do.
type Store struct {
	// Answer answers every start. Its verdict defaults to VerdictOK.
	Answer state.Started

	// StartFunc replaces the answer to Start.
	StartFunc func(start state.Start) (state.Started, humane.Error)

	// SettleFunc replaces the answer to Settle.
	SettleFunc func(settlement state.Settlement) humane.Error

	mutex       sync.Mutex
	starts      []state.Start
	takenBack   []state.Start
	failures    []state.Failure
	settlements []state.Settlement
}

var _ state.Store = (*Store)(nil)

// Start implements state.Store.
func (store *Store) Start(_ context.Context, start state.Start) (state.Started, humane.Error) {
	store.mutex.Lock()
	defer store.mutex.Unlock()

	store.starts = append(store.starts, start)

	if store.StartFunc != nil {
		return store.StartFunc(start)
	}

	answer := store.Answer
	if answer.Verdict == "" {
		answer.Verdict = state.VerdictOK
	}

	return answer, nil
}

// TakeBack implements state.Store.
func (store *Store) TakeBack(_ context.Context, start state.Start) humane.Error {
	store.mutex.Lock()
	defer store.mutex.Unlock()

	store.takenBack = append(store.takenBack, start)

	return nil
}

// TakenBack returns the requests that were taken back.
func (store *Store) TakenBack() []state.Start {
	store.mutex.Lock()
	defer store.mutex.Unlock()

	return slices.Clone(store.takenBack)
}

// Next implements state.Store. It returns the first upstream that wasn't
// tried.
func (*Store) Next(_ context.Context, start state.Start, tried []string) (state.Started, humane.Error) {
	for index, candidate := range start.Candidates {
		if !slices.Contains(tried, candidate.Upstream) {
			return state.Started{Verdict: state.VerdictOK, Candidate: index}, nil
		}
	}

	return state.Started{Verdict: state.VerdictNone}, nil
}

// Fail implements state.Store.
func (store *Store) Fail(_ context.Context, failure state.Failure) humane.Error {
	store.mutex.Lock()
	defer store.mutex.Unlock()

	store.failures = append(store.failures, failure)

	return nil
}

// SessionModel implements state.Store.
func (*Store) SessionModel(_ context.Context, _, _, proposed string) (string, humane.Error) {
	return proposed, nil
}

// Settle implements state.Store.
func (store *Store) Settle(_ context.Context, settlement state.Settlement) humane.Error {
	store.mutex.Lock()
	defer store.mutex.Unlock()

	if store.SettleFunc != nil {
		if settleErr := store.SettleFunc(settlement); settleErr != nil {
			return settleErr
		}
	}

	store.settlements = append(store.settlements, settlement)

	return nil
}

// Starts returns the recorded starts.
func (store *Store) Starts() []state.Start {
	store.mutex.Lock()
	defer store.mutex.Unlock()

	return slices.Clone(store.starts)
}

// Failures returns the recorded failures.
func (store *Store) Failures() []state.Failure {
	store.mutex.Lock()
	defer store.mutex.Unlock()

	return slices.Clone(store.failures)
}

// Settlements returns the settlements that were accepted.
func (store *Store) Settlements() []state.Settlement {
	store.mutex.Lock()
	defer store.mutex.Unlock()

	return slices.Clone(store.settlements)
}
