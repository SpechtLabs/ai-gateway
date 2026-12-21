package redis_test

import (
	"testing"
	"time"

	"github.com/spechtlabs/ai-gateway/pkg/id"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// TestWhy checks what a start says about its choice: the code and the
// numbers of every upstream it passed over, and where the session runs.
func TestWhy(t *testing.T) {
	store, now, _ := newStore(t)

	pooled := func(session string) state.Start {
		return start(id.New(), func(begin *state.Start) {
			begin.Session, begin.InputTokens = session, 100
			begin.Candidates = []state.Candidate{
				{Upstream: "a", ModelID: "m", Pool: &state.Pool{Limit: 1000, Output: 700, NewUntil: 0.8, RunningUntil: 0.95}},
				{Upstream: "b", ModelID: "m"},
			}
		})
	}

	// 800 of 1000 tokens: the mark for new sessions.
	first := mustStart(t, store, pooled("one"))
	if first.Candidate != 0 || len(first.Why) != 0 || first.Home != "" || first.LastResort {
		t.Fatalf("the first request = %+v, want the first upstream and nothing to say", first)
	}

	second := mustStart(t, store, pooled("two"))
	if want := (state.Reason{Code: state.ReasonQuota, Used: 800, Limit: 1000, Percent: 80}); second.Candidate != 1 || second.Why["a"] != want {
		t.Errorf("with a full quota: candidate %d, why %+v, want %+v", second.Candidate, second.Why, want)
	}

	// The next turn of the first session knows its upstream.
	again := mustStart(t, store, pooled("one"))
	if again.Home != "a" {
		t.Errorf("the session's upstream = %q, want a", again.Home)
	}

	// Both out after errors: the one that comes back first is tried.
	opened := now.Now().Unix()

	for _, upstream := range []string{"x", "y"} {
		failErr := store.Fail(t.Context(), state.Failure{Upstream: upstream, ModelID: "m", Kind: state.FailureServer, OpenAfter: 1, OpenFor: time.Minute})
		if failErr != nil {
			t.Fatal(failErr.Display())
		}
	}

	out := mustStart(t, store, start(id.New(), func(begin *state.Start) {
		begin.Session = ""
		begin.Candidates = []state.Candidate{{Upstream: "x", ModelID: "m"}, {Upstream: "y", ModelID: "m"}}
	}))

	if want := (state.Reason{Code: state.ReasonBreaker, Since: opened}); !out.LastResort || out.Why["x"] != want || out.Why["y"] != want {
		t.Errorf("with every upstream out: %+v, want a last resort and %+v for both", out, want)
	}
}
