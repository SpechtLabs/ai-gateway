package journal_test

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/mcp/journal"
	"github.com/spechtlabs/ai-gateway/pkg/state"
	statemocks "github.com/spechtlabs/ai-gateway/pkg/state/mocks"
)

// slow keeps a record only after it was let go.
type slow struct {
	statemocks.Calls
	release chan struct{}
}

func (calls *slow) KeepCall(ctx context.Context, call state.ToolCall) humane.Error {
	select {
	case <-calls.release:
	case <-ctx.Done():
		return humane.New("Redis did not answer in time.", "Check Redis.")
	}

	return calls.Calls.KeepCall(ctx, call)
}

func TestRecorder(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		problem  humane.Error
		calls    int
		wantKept int
		wantLost int64
	}{
		{name: "every record arrives", calls: 40, wantKept: 40},
		{name: "a record Redis doesn't take is counted as lost", problem: humane.New("Redis is away.", "Start it."), calls: 3, wantLost: 3},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			kept := &statemocks.Calls{Problem: tc.problem}

			var dropped, counted atomic.Int64

			recorder := journal.New(kept,
				journal.WithDropped(func(context.Context) { dropped.Add(1) }),
				journal.WithCounted(func(context.Context, state.ToolCall) { counted.Add(1) }))

			// The request a record belongs to is over when it is handed on.
			ended, cancel := context.WithCancel(t.Context())
			cancel()

			for range tc.calls {
				recorder.Record(ended, state.ToolCall{ID: "call", Server: "tracker", Tool: "read"})
			}

			recorder.Wait(t.Context())

			kept.Problem = nil

			waiting, _ := kept.WaitingCalls(t.Context(), 1000)
			if len(waiting) != tc.wantKept || recorder.Lost() != tc.wantLost || dropped.Load() != tc.wantLost || counted.Load() != int64(tc.calls) {
				t.Errorf("%d kept, %d lost, %d dropped, %d counted; want %d kept, %d lost, %d counted", len(waiting), recorder.Lost(), dropped.Load(), counted.Load(), tc.wantKept, tc.wantLost, tc.calls)
			}
		})
	}
}

// TestRecorderNeverHoldsACallUp fills the recorder while Redis hangs: the
// calls beyond what may be on their way return at once and are counted.
func TestRecorderNeverHoldsACallUp(t *testing.T) {
	t.Parallel()

	hanging := &slow{release: make(chan struct{})}
	recorder := journal.New(hanging)

	const sent = 400

	started := time.Now()

	for range sent {
		recorder.Record(t.Context(), state.ToolCall{ID: "call"})
	}

	if taken := time.Since(started); taken > time.Second {
		t.Fatalf("handing over %d records took %s while Redis hangs", sent, taken)
	}

	close(hanging.release)
	recorder.Wait(t.Context())

	waiting, _ := hanging.WaitingCalls(t.Context(), 1000)
	if lost := recorder.Lost(); lost == 0 || int64(len(waiting))+lost != sent {
		t.Errorf("%d kept and %d lost of %d", len(waiting), lost, sent)
	}
}
