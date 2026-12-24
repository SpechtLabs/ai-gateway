package limit_test

import (
	"strings"
	"testing"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/mcp/limit"
	"github.com/spechtlabs/ai-gateway/pkg/state/mocks"
)

func TestCallsPerMinute(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 24, 9, 0, 20, 0, time.UTC)
	tally := &mocks.Tally{}
	limiter := limit.New(tally, map[string]int{"wiki": 3}, limit.WithClock(func() time.Time { return now }))

	for call := 1; call <= 3; call++ {
		if verdict := limiter.Call(t.Context(), "entra:eva", "wiki"); verdict.Over || verdict.Limit != 3 {
			t.Fatalf("call %d = %+v, want it within the limit", call, verdict)
		}
	}

	over := limiter.Call(t.Context(), "entra:eva", "wiki")
	if !over.Over || over.Limit != 3 || over.Wait != 40*time.Second {
		t.Errorf("the fourth call = %+v, want it over the limit until the minute ends", over)
	}

	// Somebody else, and another server, have a count of their own.
	if verdict := limiter.Call(t.Context(), "entra:ben", "wiki"); verdict.Over {
		t.Errorf("another person is over the limit: %+v", verdict)
	}

	if verdict := limiter.Call(t.Context(), "entra:eva", "docs"); verdict.Over || verdict.Limit != 0 {
		t.Errorf("a server without a limit = %+v", verdict)
	}

	// The next minute starts at one.
	now = now.Add(40 * time.Second)

	if verdict := limiter.Call(t.Context(), "entra:eva", "wiki"); verdict.Over {
		t.Errorf("the first call of the next minute = %+v", verdict)
	}

	for _, key := range tally.Keys() {
		if strings.Contains(key, "eva") || strings.Contains(key, "ben") {
			t.Errorf("the key %q names a person", key)
		}
	}

	if len(tally.Keys()) != 3 {
		t.Errorf("the keys are %v, want one per person, server and minute, and none for a server without a limit", tally.Keys())
	}
}

// A store that is away costs the limit and no call.
func TestAStoreThatIsAway(t *testing.T) {
	t.Parallel()

	limiter := limit.New(&mocks.Tally{Failure: humane.New("Redis is away.", "Wait.")}, map[string]int{"wiki": 1})

	for range 5 {
		if verdict := limiter.Call(t.Context(), "entra:eva", "wiki"); verdict.Over {
			t.Fatalf("a call was refused while the store is away: %+v", verdict)
		}
	}
}
