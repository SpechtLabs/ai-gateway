package refused_test

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/gateway/refused"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// sink keeps what it was sent, and can be away.
type sink struct {
	mutex sync.Mutex
	away  bool
	calls [][]state.Refusal
	last  string
}

func (sink *sink) Refused(_ context.Context, source string, counts []state.Refusal) humane.Error {
	sink.mutex.Lock()
	defer sink.mutex.Unlock()

	if sink.away {
		return humane.New("Redis is away.", "Wait.")
	}

	slices.SortFunc(counts, func(left, right state.Refusal) int { return int(left.Minute - right.Minute) })
	sink.calls, sink.last = append(sink.calls, counts), source

	return nil
}

func TestTally(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 16, 12, 0, 30, 0, time.UTC)
	minute := now.Truncate(time.Minute).Unix()
	taking := &sink{}
	tally := refused.New(taking, "replica-1", refused.WithClock(func() time.Time { return now }))

	flush := func(wantErr bool) {
		t.Helper()

		if flushErr := tally.Flush(t.Context()); (flushErr != nil) != wantErr {
			t.Fatalf("flush = %v", flushErr)
		}
	}

	// Nothing to say costs nothing.
	flush(false)

	tally.Count(state.SideRule, "budget_exhausted")
	tally.Count(state.SideRule, "budget_exhausted")
	flush(false)

	// Redis is away for a while. The numbers wait.
	taking.away = true

	tally.Count(state.SideRule, "budget_exhausted")
	flush(true)

	now = now.Add(time.Minute)

	tally.Count(state.SideRequest, "unknown_model")
	flush(true)

	taking.away = false

	flush(false)
	flush(false)

	// Long after, the old minutes are forgotten and a new one starts at one.
	now = now.Add(time.Hour)

	tally.Count(state.SideRule, "budget_exhausted")
	flush(false)

	want := [][]state.Refusal{
		{{Minute: minute, Side: state.SideRule, Code: "budget_exhausted", Count: 2}},
		{{Minute: minute, Side: state.SideRule, Code: "budget_exhausted", Count: 3}, {Minute: minute + 60, Side: state.SideRequest, Code: "unknown_model", Count: 1}},
		{{Minute: minute + 3660, Side: state.SideRule, Code: "budget_exhausted", Count: 1}},
	}

	if len(taking.calls) != len(want) {
		t.Fatalf("sent %+v, want %d times: only changes are sent, as totals", taking.calls, len(want))
	}

	for index := range want {
		if !slices.Equal(taking.calls[index], want[index]) {
			t.Errorf("call %d = %+v, want %+v", index, taking.calls[index], want[index])
		}
	}

	if taking.last != "replica-1@1797422430" {
		t.Errorf("source = %q, want the replica and its start: a restarted replica counts from zero and must not replace the old one's numbers", taking.last)
	}
}

func TestNilTallyCountsNothing(t *testing.T) {
	t.Parallel()

	var tally *refused.Tally

	tally.Count(state.SideRule, "budget_exhausted")

	if flushErr := tally.Flush(t.Context()); flushErr != nil {
		t.Error(flushErr.Display())
	}
}

func TestSideOf(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		status int
		want   state.Side
	}{
		{name: "not signed in", status: 401, want: state.SideRequest},
		{name: "not allowed", status: 403, want: state.SideRule},
		{name: "unknown model", status: 404, want: state.SideRequest},
		{name: "malformed", status: 400, want: state.SideRequest},
		{name: "budget or limit", status: 429, want: state.SideRule},
		{name: "can't decide", status: 503, want: state.SideGateway},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := refused.SideOf(tc.status); got != tc.want {
				t.Errorf("side = %q, want %q", got, tc.want)
			}
		})
	}
}

// A refusal is on the request path of everybody who is refused, and a flood
// of them must not cost more than a counter.
func BenchmarkCount(b *testing.B) {
	tally := refused.New(&sink{}, "replica-1")

	b.ReportAllocs()
	b.RunParallel(func(parallel *testing.PB) {
		for parallel.Next() {
			tally.Count(state.SideRule, "budget_exhausted")
		}
	})
}

// When Redis is away for longer than a minute is remembered, the number it
// already has for that minute stays: zero must not replace it.
func TestTallyNeverSendsZero(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 16, 12, 0, 30, 0, time.UTC)
	taking := &sink{}
	tally := refused.New(taking, "replica-1", refused.WithClock(func() time.Time { return now }))

	tally.Count(state.SideRule, "budget_exhausted")

	if flushErr := tally.Flush(t.Context()); flushErr != nil {
		t.Fatal(flushErr.Display())
	}

	tally.Count(state.SideRule, "budget_exhausted")

	taking.away, now = true, now.Add(time.Hour)

	if tally.Flush(t.Context()) == nil {
		t.Fatal("a flush without Redis worked")
	}

	taking.away = false

	if flushErr := tally.Flush(t.Context()); flushErr != nil {
		t.Fatal(flushErr.Display())
	}

	if len(taking.calls) != 1 || taking.calls[0][0].Count != 1 {
		t.Errorf("sent %+v, want only the number from before the outage", taking.calls)
	}
}
