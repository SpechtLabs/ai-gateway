// Package grace keeps requests going for a few minutes while Redis is away
// or being restored. Each replica then decides by itself, from what it saw
// last, and charges everything once Redis is back.
//
//	grace.go   the decorator around the shared state
//	memory.go  what a replica remembers about budgets
package grace

import (
	"context"
	"errors"
	"sync"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spechtlabs/go-otel-utils/otelzap"
	"go.uber.org/zap"

	"github.com/spechtlabs/ai-gateway/pkg/metering/cost"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

const (
	// Period is how long requests continue without Redis.
	Period = 5 * time.Minute

	// drainPause is the pause between attempts to settle what waits, when
	// a replica stops.
	drainPause = 100 * time.Millisecond

	// probeInterval is the pause between attempts to reach Redis while it
	// is away, so that not every request waits for a timeout.
	probeInterval = time.Second

	// defaultAllowance is what someone can spend whose budget the replica
	// never saw.
	defaultAllowance = 5 * cost.Dollar
)

// Store decorates a state.Store.
type Store struct {
	inner     state.Store
	blocked   func() map[string]string
	logger    *otelzap.Logger
	clock     func() time.Time
	allowance cost.Micros

	// flushing is held by the one Flush that runs.
	flushing sync.Mutex

	mutex     sync.Mutex
	downSince time.Time
	probed    time.Time
	memory    *memory
	queue     []state.Settlement

	// incomplete is set while Redis answers but is empty. A lease that can
	// be renewed then says nothing about budgets, so it must not end the
	// outage, or the grace period would begin again every few seconds.
	incomplete bool

	// unsure are requests that were refused although Redis may have
	// started them. They hold a slot there until they are taken back.
	unsure []state.Start
}

var _ state.Store = (*Store)(nil)

// Option configures a Store.
type Option func(*Store)

// WithClock injects the clock.
func WithClock(clock func() time.Time) Option {
	return func(store *Store) { store.clock = clock }
}

// WithAllowance sets what unknown users can spend.
func WithAllowance(allowance cost.Micros) Option {
	return func(store *Store) { store.allowance = allowance }
}

// New wraps a store. The function returns the blocked users this replica
// knows of.
func New(inner state.Store, blocked func() map[string]string, logger *otelzap.Logger, options ...Option) *Store {
	store := &Store{inner: inner, blocked: blocked, logger: logger, clock: time.Now, allowance: defaultAllowance, memory: newMemory()}
	for _, option := range options {
		option(store)
	}

	return store
}

// Observe takes note of whether Redis answered, also outside of requests. An
// answer doesn't end an outage while Redis is empty: Restored does.
func (store *Store) Observe(problem humane.Error) {
	store.mutex.Lock()
	defer store.mutex.Unlock()

	if problem == nil && store.incomplete {
		return
	}

	store.note(problem)
}

// Restored takes note that Redis has everything a worker restores.
func (store *Store) Restored() {
	store.mutex.Lock()
	defer store.mutex.Unlock()

	if store.incomplete {
		store.incomplete = false
		store.note(nil)
	}
}

// empty takes note that Redis answered and has nothing to decide with.
func (store *Store) empty() {
	store.mutex.Lock()
	defer store.mutex.Unlock()

	store.incomplete = true
	store.note(humane.New("The state is not complete.", "Wait for a worker to restore it."))
}

func (store *Store) note(problem humane.Error) {
	// Each change is worth a line: without Redis, nobody checks quotas.
	switch {
	case problem == nil && !store.downSince.IsZero():
		store.logger.Info("the shared state is back", zap.Duration("away", store.clock().Sub(store.downSince)))
	case problem != nil && store.downSince.IsZero():
		store.logger.Error("the shared state doesn't work, going on from memory", zap.Error(problem), zap.NamedError("cause", errors.Unwrap(problem)))
	}

	store.observe(problem == nil)
}

func (store *Store) observe(answered bool) {
	store.probed = store.clock()

	switch {
	case answered:
		store.downSince = time.Time{}
	case store.downSince.IsZero():
		store.downSince = store.clock()
	}
}

// Away reports whether Redis is away at the moment.
func (store *Store) Away() bool {
	store.mutex.Lock()
	defer store.mutex.Unlock()

	return !store.downSince.IsZero()
}

// Expired reports whether Redis is away for too long.
func (store *Store) Expired() bool {
	store.mutex.Lock()
	defer store.mutex.Unlock()

	return !store.downSince.IsZero() && store.clock().Sub(store.downSince) > Period
}

// Waiting returns how many settlements wait for Redis.
func (store *Store) Waiting() int {
	store.mutex.Lock()
	defer store.mutex.Unlock()

	return len(store.queue)
}

// reachable reports whether it is worth asking Redis.
func (store *Store) reachable() bool {
	store.mutex.Lock()
	defer store.mutex.Unlock()

	if store.downSince.IsZero() || store.clock().Sub(store.probed) >= probeInterval {
		store.probed = store.clock()

		return true
	}

	return false
}

// Start implements state.Store.
func (store *Store) Start(ctx context.Context, start state.Start) (state.Started, humane.Error) {
	if store.reachable() {
		started, startErr := store.inner.Start(ctx, start)
		complete := startErr == nil && started.Verdict != state.VerdictRebuilding && started.Verdict != state.VerdictNoLease

		if ctx.Err() != nil {
			if startErr != nil {
				store.later(start)
			}

			return started, startErr
		}

		switch {
		case complete:
			store.Restored()
			store.Observe(nil)
			store.remember(start, started)

			return started, nil
		case startErr == nil:
			store.empty()
		default:
			store.Observe(startErr)

			alone, aloneErr := store.withoutRedis(start)
			if aloneErr != nil || alone.Verdict != state.VerdictOK {
				store.later(start)
			}

			return alone, aloneErr
		}
	}

	return store.withoutRedis(start)
}

func (store *Store) withoutRedis(start state.Start) (state.Started, humane.Error) {
	if store.Expired() {
		return state.Started{}, humane.New("Redis is away for too long.", "Check Redis and the workers.")
	}

	return store.alone(start), nil
}

// later remembers a request that doesn't run although Redis may have
// started it: the answer got lost. Flush frees what it holds.
func (store *Store) later(start state.Start) {
	store.mutex.Lock()
	defer store.mutex.Unlock()

	store.unsure = append(store.unsure, start)
}

// TakeBack implements state.Store.
func (store *Store) TakeBack(ctx context.Context, start state.Start) humane.Error {
	if store.reachable() {
		backErr := store.inner.TakeBack(ctx, start)
		if backErr == nil {
			return nil
		}

		store.Observe(backErr)
	}

	store.later(start)

	return nil
}

func (store *Store) remember(start state.Start, started state.Started) {
	store.mutex.Lock()
	defer store.mutex.Unlock()

	store.memory.see(start.Event.User, started.Budgets)

	if started.Verdict == state.VerdictOK {
		store.memory.begin(start.Event.RequestID, start.Event.User)
	}
}

// alone decides without Redis.
func (store *Store) alone(start state.Start) state.Started {
	user := start.Event.User
	if reason, isBlocked := store.blocked()[user]; isBlocked {
		return state.Started{Verdict: state.VerdictBlocked, Reason: reason, Degraded: true}
	}

	store.mutex.Lock()
	defer store.mutex.Unlock()

	budgets, exhausted := store.memory.check(user, start.Budgets, store.allowance, store.clock().Unix())
	if exhausted >= 0 {
		return state.Started{Verdict: state.VerdictBudget, Budgets: budgets, Exhausted: exhausted, Degraded: true}
	}

	if store.memory.running[user] >= start.MaxConcurrent {
		return state.Started{Verdict: state.VerdictBusy, Budgets: budgets, Degraded: true}
	}

	started := pick(start, nil)
	started.Budgets = budgets

	if started.Verdict == state.VerdictOK {
		store.memory.begin(start.Event.RequestID, user)
	}

	return started
}

// pick takes the preferred upstream, or the first that wasn't tried.
func pick(start state.Start, tried []string) state.Started {
	chosen := -1

	for index, candidate := range start.Candidates {
		failed := false
		for _, name := range tried {
			failed = failed || name == candidate.Upstream
		}

		if failed {
			continue
		}

		if chosen < 0 || (len(start.Origins) > 0 && candidate.Upstream == start.Origins[0]) {
			chosen = index
		}
	}

	if chosen < 0 {
		return state.Started{Verdict: state.VerdictNone, Degraded: true}
	}

	return state.Started{Verdict: state.VerdictOK, Candidate: chosen, Degraded: true}
}

// Next implements state.Store.
func (store *Store) Next(ctx context.Context, start state.Start, tried []string) (state.Started, humane.Error) {
	if store.reachable() {
		started, nextErr := store.inner.Next(ctx, start, tried)
		store.Observe(nextErr)

		if nextErr == nil {
			return started, nil
		}
	}

	return pick(start, tried), nil
}

// Fail implements state.Store. Without Redis, every request finds out about
// the failure by itself.
func (store *Store) Fail(ctx context.Context, failure state.Failure) humane.Error {
	if !store.reachable() {
		return nil
	}

	return store.inner.Fail(ctx, failure)
}

// SessionModel implements state.Store.
func (store *Store) SessionModel(ctx context.Context, session, name, proposed string) (string, humane.Error) {
	if store.reachable() {
		if chosen, chooseErr := store.inner.SessionModel(ctx, session, name, proposed); chooseErr == nil {
			return chosen, nil
		}
	}

	return proposed, nil
}

// Settle implements state.Store. It never fails: what Redis can't take now
// waits in memory, and in the log in case the replica dies.
func (store *Store) Settle(ctx context.Context, settlement state.Settlement) humane.Error {
	store.mutex.Lock()
	store.memory.finish(settlement)
	store.mutex.Unlock()

	if store.reachable() {
		settleErr := store.inner.Settle(ctx, settlement)
		if settleErr == nil {
			return nil
		}

		store.Observe(settleErr)
	}

	settlement.Late = true

	store.logger.Ctx(ctx).Warn("request settled later", zap.Any("settlement", settlement))

	store.mutex.Lock()
	defer store.mutex.Unlock()

	store.queue = append(store.queue, settlement)

	return nil
}

// Flush settles what waited. Call it again and again.
//
// Only one Flush runs at a time, and the others wait for it. A replica that
// stops flushes a last time while its loop may be in the middle of doing
// the same. Two of them at once would both send the first settlement and
// then each take one off the list, so that the second one was never sent.
func (store *Store) Flush(ctx context.Context) humane.Error {
	store.flushing.Lock()
	defer store.flushing.Unlock()

	if backErr := store.free(ctx); backErr != nil {
		return backErr
	}

	for {
		store.mutex.Lock()

		if len(store.queue) == 0 {
			store.mutex.Unlock()

			return nil
		}

		next := store.queue[0]
		store.mutex.Unlock()

		settleErr := store.inner.Settle(ctx, next)
		if settleErr == nil {
			// Redis settles nothing before it is restored.
			store.Restored()
		}

		store.Observe(settleErr)

		if settleErr != nil {
			return humane.Wrap(settleErr, "Requests still wait to be settled.", "Check Redis.")
		}

		store.mutex.Lock()
		store.queue = store.queue[1:]
		store.mutex.Unlock()
	}
}

// free gives back what refused requests may hold.
func (store *Store) free(ctx context.Context) humane.Error {
	for {
		store.mutex.Lock()

		if len(store.unsure) == 0 {
			store.mutex.Unlock()

			return nil
		}

		next := store.unsure[0]
		store.mutex.Unlock()

		if backErr := store.inner.TakeBack(ctx, next); backErr != nil {
			store.Observe(backErr)

			return humane.Wrap(backErr, "Refused requests may still hold a slot.", "Check Redis.")
		}

		store.mutex.Lock()
		store.unsure = store.unsure[1:]
		store.mutex.Unlock()
	}
}

// Drain settles what waited and tries again until nothing waits or ctx
// ends, which the caller bounds. It is the last thing a replica does. On a
// Redis that a worker is about to fill, one Flush would give up a moment
// too early and leave the last requests in the log alone.
func (store *Store) Drain(ctx context.Context) humane.Error {
	for {
		flushErr := store.Flush(ctx)
		if flushErr == nil {
			return nil
		}

		pause := time.NewTimer(drainPause) //nolint:golint-sl,nolintlint // A pause between two attempts. Nothing depends on when it ends.

		select {
		case <-ctx.Done():
			pause.Stop()

			return flushErr
		case <-pause.C:
		}
	}
}
