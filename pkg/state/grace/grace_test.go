package grace_test

import (
	"context"
	"strconv"
	"sync"
	"testing"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spechtlabs/go-otel-utils/otelzap"
	"go.uber.org/zap"

	"github.com/spechtlabs/ai-gateway/pkg/metering/cost"
	"github.com/spechtlabs/ai-gateway/pkg/state"
	"github.com/spechtlabs/ai-gateway/pkg/state/grace"
	"github.com/spechtlabs/ai-gateway/pkg/state/mocks"
)

// outage is a Redis that can be switched off.
type outage struct {
	inner *mocks.Store
	store *grace.Store
	now   time.Time
	down  bool
}

func newOutage() *outage {
	test := &outage{now: time.Unix(1_800_000_000, 0)}
	away := func() humane.Error {
		if test.down {
			return humane.New("connection refused", "Start Redis.")
		}

		return nil
	}

	test.inner = &mocks.Store{
		StartFunc: func(state.Start) (state.Started, humane.Error) {
			return state.Started{Verdict: state.VerdictOK, Budgets: []state.BudgetState{{Name: "weekly", Spent: 90, Limit: 100, End: test.now.Unix() + 3600}}}, away()
		},
		SettleFunc: func(state.Settlement) humane.Error { return away() },
	}
	test.store = grace.New(test.inner, func() map[string]string { return map[string]string{"blocked": "reason"} }, otelzap.New(zap.NewNop()),
		grace.WithClock(func() time.Time { return test.now }), grace.WithAllowance(20))

	return test
}

func (test *outage) start(t *testing.T, request, user string) state.Verdict {
	t.Helper()

	started, startErr := test.store.Start(t.Context(), state.Start{
		MaxConcurrent: 2, Budgets: []state.Budget{{Name: "weekly", Limit: 100}}, Candidates: []state.Candidate{{Upstream: "a"}}, Event: state.Event{RequestID: request, User: user},
	})
	if startErr != nil {
		return "error"
	}

	return started.Verdict
}

func (test *outage) settle(t *testing.T, request, user string, spent cost.Micros) {
	t.Helper()

	if settleErr := test.store.Settle(t.Context(), state.Settlement{Budgets: []state.Budget{{Name: "weekly"}}, Event: state.Event{RequestID: request, User: user, Cost: spent}}); settleErr != nil {
		t.Fatal(settleErr.Display())
	}
}

func TestOutage(t *testing.T) {
	t.Parallel()

	test := newOutage()
	expect := func(request, user string, want state.Verdict) {
		t.Helper()

		if got := test.start(t, request, user); got != want {
			t.Errorf("%s of %s = %s, want %s", request, user, got, want)
		}
	}

	expect("q1", "known", state.VerdictOK)
	test.settle(t, "q1", "known", 5)

	test.down = true
	test.now = test.now.Add(time.Minute)

	expect("q2", "known", state.VerdictOK)
	test.settle(t, "q2", "known", 5)
	expect("q3", "known", state.VerdictBudget)
	expect("q4", "blocked", state.VerdictBlocked)

	expect("q5", "stranger", state.VerdictOK)
	expect("q6", "stranger", state.VerdictOK)
	expect("q7", "stranger", state.VerdictBusy)
	test.settle(t, "q5", "stranger", 20)
	expect("q8", "stranger", state.VerdictBudget)

	if test.store.Waiting() != 2 || test.store.Flush(t.Context()) == nil {
		t.Fatalf("%d settlements wait, want 2", test.store.Waiting())
	}

	test.now = test.now.Add(grace.Period + time.Second)
	expect("q9", "known", "error")

	if !test.store.Expired() {
		t.Error("the grace period has no end")
	}

	test.down = false

	if flushErr := test.store.Flush(t.Context()); flushErr != nil || test.store.Waiting() != 0 || test.store.Away() {
		t.Fatalf("flush = %v, %d wait", flushErr, test.store.Waiting())
	}

	if settled := test.inner.Settlements(); len(settled) != 3 {
		t.Errorf("%d settlements arrived, want 3", len(settled))
	}

	expect("q10", "known", state.VerdictOK)
}

// An empty Redis would give everyone a fresh budget.
func TestRebuilding(t *testing.T) {
	t.Parallel()

	test := newOutage()
	test.inner.StartFunc = func(state.Start) (state.Started, humane.Error) {
		return state.Started{Verdict: state.VerdictRebuilding}, nil
	}

	if got := test.start(t, "q1", "stranger"); got != state.VerdictOK || !test.store.Away() {
		t.Errorf("verdict = %s", got)
	}
}

// A replica that stops on a Redis that isn't filled yet waits for the worker
// instead of giving up, as long as it is given time.
func TestDrain(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		// refusals is how often Redis refuses before it takes settlements.
		refusals    int
		patience    time.Duration
		wantWaiting int
		wantSettled int
	}{
		{name: "nothing is in the way", patience: time.Second, wantSettled: 2},
		{name: "the worker fills Redis a moment later", refusals: 3, patience: 5 * time.Second, wantSettled: 2},
		{name: "Redis stays away", refusals: 1 << 30, patience: 300 * time.Millisecond, wantWaiting: 2},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var (
				mutex   sync.Mutex
				refused int
				settled []string
			)

			test := newOutage()
			test.down = true
			test.start(t, "q1", "eva")
			test.start(t, "q2", "eva")
			test.settle(t, "q1", "eva", 5)
			test.settle(t, "q2", "eva", 5)

			test.inner.SettleFunc = func(settlement state.Settlement) humane.Error {
				mutex.Lock()
				defer mutex.Unlock()

				if refused < tc.refusals {
					refused++

					return humane.New("REBUILDING the state is not restored yet", "Wait for a worker.")
				}

				settled = append(settled, settlement.Event.RequestID)

				return nil
			}

			ctx, cancel := context.WithTimeout(t.Context(), tc.patience)
			defer cancel()

			drainErr := test.store.Drain(ctx)

			mutex.Lock()
			defer mutex.Unlock()

			if (drainErr != nil) != (tc.wantWaiting > 0) || test.store.Waiting() != tc.wantWaiting || len(settled) != tc.wantSettled {
				t.Fatalf("drain = %v, %d wait, settled %v", drainErr, test.store.Waiting(), settled)
			}
		})
	}
}

// Two flushes at once, as when a replica stops while its loop runs, send
// every settlement once and lose none.
func TestFlushTwice(t *testing.T) {
	t.Parallel()

	const requests = 200

	var (
		mutex   sync.Mutex
		settled = map[string]int{}
	)

	test := newOutage()
	test.down = true

	for index := range requests {
		test.settle(t, "q"+strconv.Itoa(index), "eva", 1)
	}

	test.inner.SettleFunc = func(settlement state.Settlement) humane.Error {
		mutex.Lock()
		defer mutex.Unlock()

		settled[settlement.Event.RequestID]++

		return nil
	}

	var flushing sync.WaitGroup

	for range 4 {
		flushing.Go(func() {
			if flushErr := test.store.Flush(t.Context()); flushErr != nil {
				t.Error(flushErr.Display())
			}
		})
	}

	flushing.Wait()

	if len(settled) != requests || test.store.Waiting() != 0 {
		t.Fatalf("%d of %d requests were settled, %d wait", len(settled), requests, test.store.Waiting())
	}

	for request, times := range settled {
		if times != 1 {
			t.Fatalf("%s was settled %d times", request, times)
		}
	}
}
