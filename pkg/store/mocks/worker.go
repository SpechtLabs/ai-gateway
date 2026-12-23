package mocks

import (
	"context"
	"maps"
	"slices"
	"sync"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/state"
	"github.com/spechtlabs/ai-gateway/pkg/store"
)

// Worker records what the background jobs store.
type Worker struct {
	// Problem fails every method, if set.
	Problem humane.Error

	// Restored is the answer to Restore.
	Restored state.Restored

	mutex    sync.Mutex
	events   []state.Charged
	prices   []store.Price
	breaks   []state.Break
	refusals []state.Refusal
	waiting  []state.Charged
	contents []state.Content
	until    time.Time
	expired  int

	expiredAt time.Time

	denials      []state.Denial
	calls        []state.ToolCall
	callsBefore  time.Time
	deniedBefore time.Time

	vault map[string]state.Vaulted
}

// SaveVault implements store.Worker.
func (worker *Worker) SaveVault(_ context.Context, entries []state.Vaulted) humane.Error {
	if worker.Problem != nil {
		return worker.Problem
	}

	worker.mutex.Lock()
	defer worker.mutex.Unlock()

	if worker.vault == nil {
		worker.vault = map[string]state.Vaulted{}
	}

	for _, entry := range entries {
		key := entry.Kind + "\x00" + entry.User + "\x00" + entry.Server
		if worker.vault[key].Version < entry.Version {
			worker.vault[key] = entry
		}
	}

	return nil
}

// Vault implements store.Worker.
func (worker *Worker) Vault(context.Context) ([]state.Vaulted, humane.Error) {
	worker.mutex.Lock()
	defer worker.mutex.Unlock()

	entries := make([]state.Vaulted, 0, len(worker.vault))
	for _, key := range slices.Sorted(maps.Keys(worker.vault)) {
		entries = append(entries, worker.vault[key])
	}

	return entries, worker.Problem
}

// SaveRefusals implements store.Worker.
func (worker *Worker) SaveRefusals(_ context.Context, refusals []state.Refusal) humane.Error {
	if worker.Problem != nil {
		return worker.Problem
	}

	worker.mutex.Lock()
	defer worker.mutex.Unlock()

	worker.refusals = append(worker.refusals, refusals...)

	return nil
}

// Refusals returns what SaveRefusals got.
func (worker *Worker) Refusals() []state.Refusal {
	worker.mutex.Lock()
	defer worker.mutex.Unlock()

	return slices.Clone(worker.refusals)
}

// SaveBreaks implements store.Worker.
func (worker *Worker) SaveBreaks(_ context.Context, breaks []state.Break) humane.Error {
	if worker.Problem != nil {
		return worker.Problem
	}

	worker.mutex.Lock()
	defer worker.mutex.Unlock()

	worker.breaks = append(worker.breaks, breaks...)

	return nil
}

// Waiting returns the events the last Restore was told about.
func (worker *Worker) Waiting() []state.Charged {
	worker.mutex.Lock()
	defer worker.mutex.Unlock()

	return append([]state.Charged(nil), worker.waiting...)
}

// Breaks returns what SaveBreaks got.
func (worker *Worker) Breaks() []state.Break {
	worker.mutex.Lock()
	defer worker.mutex.Unlock()

	return append([]state.Break{}, worker.breaks...)
}

var _ store.Worker = (*Worker)(nil)

// Ingest implements store.Worker.
func (worker *Worker) Ingest(_ context.Context, events []state.Charged) humane.Error {
	if worker.Problem != nil {
		return worker.Problem
	}

	worker.mutex.Lock()
	defer worker.mutex.Unlock()

	worker.events = append(worker.events, events...)

	return nil
}

// SaveCalls implements store.Worker.
func (worker *Worker) SaveCalls(_ context.Context, calls []state.ToolCall) humane.Error {
	if worker.Problem != nil {
		return worker.Problem
	}

	worker.mutex.Lock()
	defer worker.mutex.Unlock()

	worker.calls = append(worker.calls, calls...)

	return nil
}

// Calls returns what SaveCalls got, and the moment the last call of
// ExpireCalls was given.
func (worker *Worker) Calls() ([]state.ToolCall, time.Time) {
	worker.mutex.Lock()
	defer worker.mutex.Unlock()

	return slices.Clone(worker.calls), worker.callsBefore
}

// ExpireCalls implements store.Worker.
func (worker *Worker) ExpireCalls(_ context.Context, before time.Time) humane.Error {
	worker.mutex.Lock()
	defer worker.mutex.Unlock()

	worker.callsBefore = before

	return worker.Problem
}

// ExpireStops implements store.Worker.
func (worker *Worker) ExpireStops(context.Context, time.Time) humane.Error {
	return worker.Problem
}

// ExpireClientGrants implements store.Worker.
func (worker *Worker) ExpireClientGrants(context.Context, time.Time) humane.Error {
	return worker.Problem
}

// SaveDenials implements store.Worker.
func (worker *Worker) SaveDenials(_ context.Context, denials []state.Denial) humane.Error {
	if worker.Problem != nil {
		return worker.Problem
	}

	worker.mutex.Lock()
	defer worker.mutex.Unlock()

	worker.denials = append(worker.denials, denials...)

	return nil
}

// Denials returns what SaveDenials got, and the moment the last call of
// ExpireDenials was given.
func (worker *Worker) Denials() ([]state.Denial, time.Time) {
	worker.mutex.Lock()
	defer worker.mutex.Unlock()

	return slices.Clone(worker.denials), worker.deniedBefore
}

// ExpireDenials implements store.Worker.
func (worker *Worker) ExpireDenials(_ context.Context, before time.Time) humane.Error {
	worker.mutex.Lock()
	defer worker.mutex.Unlock()

	worker.deniedBefore = before

	return worker.Problem
}

// SaveContent implements store.Worker.
func (worker *Worker) SaveContent(_ context.Context, contents []state.Content, _, until time.Time) humane.Error {
	if worker.Problem != nil {
		return worker.Problem
	}

	worker.mutex.Lock()
	defer worker.mutex.Unlock()

	worker.contents, worker.until = append(worker.contents, contents...), until

	return nil
}

// Contents returns what SaveContent got, and until when the last of it is
// kept.
func (worker *Worker) Contents() ([]state.Content, time.Time) {
	worker.mutex.Lock()
	defer worker.mutex.Unlock()

	return slices.Clone(worker.contents), worker.until
}

// ExpireContent implements store.Worker.
func (worker *Worker) ExpireContent(_ context.Context, now time.Time) humane.Error {
	worker.mutex.Lock()
	defer worker.mutex.Unlock()

	worker.expired, worker.expiredAt = worker.expired+1, now

	return worker.Problem
}

// Expired counts the calls of ExpireContent, and returns the time the last
// one was given.
func (worker *Worker) Expired() (int, time.Time) {
	worker.mutex.Lock()
	defer worker.mutex.Unlock()

	return worker.expired, worker.expiredAt
}

// Restore implements store.Worker.
func (worker *Worker) Restore(_ context.Context, _ time.Time, waiting []state.Charged) (state.Restored, humane.Error) {
	worker.mutex.Lock()
	worker.waiting = append([]state.Charged(nil), waiting...)
	worker.mutex.Unlock()

	return worker.Restored, worker.Problem
}

// Maintain implements store.Worker.
func (worker *Worker) Maintain(context.Context, time.Time, time.Duration) humane.Error {
	return worker.Problem
}

// SavePrices implements store.Worker.
func (worker *Worker) SavePrices(_ context.Context, prices []store.Price, _ time.Time) humane.Error {
	worker.mutex.Lock()
	defer worker.mutex.Unlock()

	worker.prices = append(worker.prices[:0:0], prices...)

	return worker.Problem
}

// Events returns what was stored.
func (worker *Worker) Events() []state.Charged {
	worker.mutex.Lock()
	defer worker.mutex.Unlock()

	return append([]state.Charged{}, worker.events...)
}

// Prices returns the prices that were stored last.
func (worker *Worker) Prices() []store.Price {
	worker.mutex.Lock()
	defer worker.mutex.Unlock()

	return append([]store.Price{}, worker.prices...)
}
