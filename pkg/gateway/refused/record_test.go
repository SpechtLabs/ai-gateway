package refused_test

import (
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

// TestRecorderWithoutRedis proves that a refusal that can't be recorded
// costs nothing else, and that no recorder at all is fine.
func TestRecorderWithoutRedis(t *testing.T) {
	t.Parallel()

	away := refused.NewRecorder(&mocks.Denials{Problem: humane.New("Redis is away.", "Start it.")})
	away.Record(t.Context(), state.Denial{RequestID: "r", User: "eva"})
	away.Wait(t.Context())

	var none *refused.Recorder
	if none.Record(t.Context(), state.Denial{RequestID: "r", User: "eva"}) {
		t.Error("Record() of no recorder = true")
	}
}
