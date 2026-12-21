package execute

import (
	"slices"
	"testing"
	"time"

	"github.com/spechtlabs/ai-gateway/pkg/metering/cost"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// TestCloseTrace checks what the end of a request adds to its trace from
// the facts the event has by then: searches the gateway ran, reasoning it
// opened, a secret it replaced, and what it left out.
func TestCloseTrace(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		change func(run *run)
		want   []state.Reason
	}{
		{name: "nothing happened", change: func(*run) {}},
		{name: "the gateway searched the web", change: func(run *run) { run.event.Searches = 2 },
			want: []state.Reason{{Code: state.ReasonSearch, Number: 2}}},
		{name: "sealed reasoning was opened", change: func(run *run) { run.event.Converted = 3 },
			want: []state.Reason{{Code: state.ReasonOpened, Number: 3}}},
		{name: "a secret was replaced", change: func(run *run) { run.redacted = true },
			want: []state.Reason{{Code: state.ReasonRedacted}}},
		{name: "betas the upstream doesn't know", change: func(run *run) {
			run.event.Dropped = []string{"anthropic-beta.context-1m", "temperature", "anthropic-beta.files-api"}
		}, want: []state.Reason{{Code: state.ReasonParameterDropped, Name: "temperature"}, {Code: state.ReasonBetasDropped, Name: "context-1m, files-api"}}},
		{name: "the header of betas stayed behind", change: func(run *run) { run.event.Dropped = []string{droppedBetaHeader} },
			want: []state.Reason{{Code: state.ReasonBetasDropped}}},
		{name: "all of it, once each", change: func(run *run) {
			run.event.Searches, run.event.Converted, run.redacted = 1, 1, true
			run.event.Dropped = []string{"top_k", "top_k", droppedBetaHeader}
		}, want: []state.Reason{{Code: state.ReasonParameterDropped, Name: "top_k"}, {Code: state.ReasonBetasDropped}, {Code: state.ReasonSearch, Number: 1}, {Code: state.ReasonOpened, Number: 1}, {Code: state.ReasonRedacted}}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			running := &run{job: &Job{}}
			running.tracing.open(running.job)
			running.start.Budgets, running.start.Estimate, running.event.Cost = []state.Budget{{Name: "weekly"}}, cost.Micros(50), cost.Micros(40)
			tc.change(running)

			running.closeTrace(time.Date(2026, 5, 4, 10, 0, 0, 0, time.UTC))

			trace := running.event.Trace
			if trace == nil || !slices.Equal(trace.Changes, tc.want) {
				t.Fatalf("changes = %+v, want %+v", trace.Changes, tc.want)
			}

			for _, change := range trace.Changes {
				if change.Sentence() == "" {
					t.Errorf("%q has no sentence", change.Code)
				}
			}

			if want := []state.TraceBudget{{Name: "weekly", Reserved: 50, Settled: 40}}; !slices.Equal(trace.Budgets, want) {
				t.Errorf("budgets = %+v, want %+v", trace.Budgets, want)
			}
		})
	}
}

// TestTraceSaysWhatMayNotBeStored checks that the trace carries the rule of
// zero data retention, which the list of events reads to say why nothing
// was kept of a request.
func TestTraceSaysWhatMayNotBeStored(t *testing.T) {
	t.Parallel()

	for _, forbidden := range []bool{true, false} {
		running := &run{job: &Job{}}
		running.job.Decision.ZeroRetention = forbidden
		running.tracing.open(running.job)
		running.closeTrace(time.Date(2026, 5, 4, 10, 0, 0, 0, time.UTC))

		if trace := running.event.Trace; trace == nil || trace.ZeroRetention != forbidden {
			t.Errorf("with zero retention %v the trace says %+v", forbidden, trace)
		}
	}
}
