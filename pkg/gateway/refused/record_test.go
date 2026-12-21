package refused_test

import (
	"context"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/gateway/refused"
	"github.com/spechtlabs/ai-gateway/pkg/state"
	"github.com/spechtlabs/ai-gateway/pkg/state/mocks"
)

func TestRecorder(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 5, 4, 10, 0, 30, 0, time.UTC)
	denials := &mocks.Denials{}
	recorder := refused.NewRecorder(denials, refused.WithPerMinute(2), refused.WithRecorderClock(func() time.Time { return now }))

	steps := []struct {
		name  string
		user  string
		after time.Duration
		want  bool
	}{
		{name: "the first of a person", user: "eva", want: true},
		{name: "the second", user: "eva", want: true},
		{name: "the third in the same minute is only counted", user: "eva"},
		{name: "another person has a limit of their own", user: "sam", want: true},
		{name: "nobody in particular is never recorded", user: ""},
		{name: "the next minute starts over", user: "eva", after: 30 * time.Second, want: true},
	}

	recorded := 0

	for _, step := range steps {
		now = now.Add(step.after)

		if got := recorder.Record(t.Context(), state.Denial{RequestID: step.name, User: step.user}); got != step.want {
			t.Errorf("%s: recorded = %v, want %v", step.name, got, step.want)
		}

		if step.want {
			recorded++
		}
	}

	recorder.Wait(t.Context())

	if waiting, _ := denials.WaitingDenials(t.Context(), 100); len(waiting) != recorded {
		t.Errorf("%d refusals were handed over, want %d", len(waiting), recorded)
	}
}

// TestRecorderCountsTheRest follows a person who is refused more often than
// the recorder records: after the minute, their last record comes again
// with the number of refusals that followed it.
func TestRecorderCountsTheRest(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 5, 4, 10, 0, 30, 0, time.UTC)
	denials := &mocks.Denials{}
	dropped := 0
	recorder := refused.NewRecorder(denials, refused.WithPerMinute(2), refused.WithRecorderClock(func() time.Time { return now }),
		refused.WithDropped(func(context.Context) { dropped++ }))

	for index := range 7 {
		recorder.Record(t.Context(), state.Denial{RequestID: "eva-" + strconv.Itoa(index), User: "eva"})
	}

	recorder.Record(t.Context(), state.Denial{RequestID: "sam-0", User: "sam"})
	recorder.Wait(t.Context())

	// The minute isn't over, so nothing is known for good.
	if flushErr := recorder.Flush(t.Context()); flushErr != nil {
		t.Fatalf("Flush() = %v", flushErr)
	}

	if waiting, _ := denials.WaitingDenials(t.Context(), 100); len(waiting) != 3 {
		t.Fatalf("%d records were handed over within the minute, want 3", len(waiting))
	}

	// While Redis is away the count waits.
	now = now.Add(time.Minute)
	denials.Problem = humane.New("Redis is away.", "Start it.")

	if flushErr := recorder.Flush(t.Context()); flushErr == nil {
		t.Fatal("Flush() = nil, though Redis is away")
	}

	denials.Problem = nil

	for range 2 {
		if flushErr := recorder.Flush(t.Context()); flushErr != nil {
			t.Fatalf("Flush() = %v", flushErr)
		}
	}

	waiting, _ := denials.WaitingDenials(t.Context(), 100)
	if len(waiting) != 4 {
		t.Fatalf("%d records were handed over, want the three and one with the count", len(waiting))
	}

	if summary := waiting[3].Denial; summary.RequestID != "eva-1" || summary.More != 5 || summary.User != "eva" {
		t.Errorf("the count = %+v, want 5 more after the last record of eva", summary)
	}

	// A replica that stops doesn't wait for the minute to end.
	for index := range 3 {
		recorder.Record(t.Context(), state.Denial{RequestID: "late-" + strconv.Itoa(index), User: "eva"})
	}

	recorder.Wait(t.Context())

	if finishErr := recorder.Finish(t.Context()); finishErr != nil {
		t.Fatalf("Finish() = %v", finishErr)
	}

	waiting, _ = denials.WaitingDenials(t.Context(), 100)
	if last := waiting[len(waiting)-1].Denial; len(waiting) != 7 || last.RequestID != "late-1" || last.More != 1 {
		t.Errorf("after Finish() the last of %d records = %+v, want 1 more after late-1", len(waiting), last)
	}

	if dropped != 0 {
		t.Errorf("%d records were counted as dropped, want none", dropped)
	}
}

// TestRecorderWithoutRedis proves that a refusal that can't be recorded
// costs nothing else, and that no recorder at all is fine.
func TestRecorderWithoutRedis(t *testing.T) {
	t.Parallel()

	var dropped atomic.Int64

	away := refused.NewRecorder(&mocks.Denials{Problem: humane.New("Redis is away.", "Start it.")}, refused.WithDropped(func(context.Context) { dropped.Add(1) }))
	away.Record(t.Context(), state.Denial{RequestID: "r", User: "eva"})
	away.Wait(t.Context())

	if dropped.Load() != 1 {
		t.Errorf("%d records were counted as dropped, want the one", dropped.Load())
	}

	var none *refused.Recorder
	if none.Record(t.Context(), state.Denial{RequestID: "r", User: "eva"}) {
		t.Error("Record() of no recorder = true")
	}
}
