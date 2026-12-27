package execute

import (
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/gateway/decide"
	"github.com/spechtlabs/ai-gateway/pkg/metering/cost"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/routing/route"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// TestDenied checks what the executor says about a request the shared
// state let not start.
func TestDenied(t *testing.T) {
	t.Parallel()

	weekly := []state.BudgetState{{Name: "daily"}, {Name: "weekly", Spent: cost.Micros(41_500_000), Limit: cost.Micros(40_000_000)}}
	full := state.Reason{Code: state.ReasonQuota, Used: 950, Limit: 1000, Percent: 95}

	cases := []struct {
		name         string
		code         protocol.Code
		started      state.Started
		want         state.Reason
		wantSentence string
		wantSkipped  []string
	}{
		{name: "a used-up budget, with its money", code: protocol.CodeBudget, started: state.Started{Budgets: weekly, Exhausted: 1},
			want: state.Reason{Code: state.ReasonRefusedBudget, Name: "weekly", Used: 41_500_000, Limit: 40_000_000}, wantSentence: `The budget "weekly" is used up: $41.50 of $40.00.`},
		{name: "a budget without the model", code: protocol.CodeBudgetModel, started: state.Started{Budgets: weekly, Exhausted: 0},
			want: state.Reason{Code: state.ReasonRefusedBudgetModel, Name: "daily"}, wantSentence: `The budget "daily" has nothing for this model.`},
		{name: "a budget the state didn't name", code: protocol.CodeBudget, started: state.Started{Exhausted: 3},
			want: state.Reason{Code: state.ReasonRefusedBudget}, wantSentence: "A budget is used up."},
		{name: "a blocked account", code: protocol.CodeBlocked, want: state.Reason{Code: state.ReasonRefusedBlocked}},
		{name: "too many at once", code: protocol.CodeConcurrency, want: state.Reason{Code: state.ReasonRefusedBusy}},
		{name: "every quota is full, and each upstream says how full", code: protocol.CodeQuotaFull, started: state.Started{Why: map[string]state.Reason{"a": full}},
			want: state.Reason{Code: state.ReasonRefusedQuota}, wantSkipped: []string{"a"}},
		{name: "a state that didn't answer", code: protocol.CodeStateUnavailable, want: state.Reason{Code: state.ReasonRefusedOther, Name: "state_unavailable"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			job := &Job{Renamed: state.Reason{Code: state.ReasonAlias, Name: "opus"}}
			job.Decision.Allowed = state.Reason{Code: state.ReasonGrantRule, Name: "all", Detail: "a.sigil:4 (everyone)"}
			job.Decision.Candidates = []decide.Candidate{{Target: route.Target{Upstream: "a", ModelID: "a-opus"}}, {Target: route.Target{Upstream: "b", ModelID: "b-opus"}}}

			trace := (&run{job: job}).denied(tc.started, &protocol.Failure{Code: tc.code})

			if trace.Refused != tc.want || trace.Renamed != job.Renamed || trace.Allowed != job.Decision.Allowed {
				t.Errorf("trace = %+v, want refused %+v with how the name became the model and what allowed it", trace, tc.want)
			}

			if tc.wantSentence != "" && trace.Refused.Sentence() != tc.wantSentence {
				t.Errorf("sentence = %q, want %q", trace.Refused.Sentence(), tc.wantSentence)
			}

			skipped := make([]string, 0, len(trace.Candidates))
			for _, candidate := range trace.Candidates {
				skipped = append(skipped, candidate.Upstream)

				if candidate.Outcome != state.OutcomeSkipped || candidate.Reason != full || candidate.ModelID == "" {
					t.Errorf("candidate = %+v, want it skipped with how full it was", candidate)
				}
			}

			if len(skipped) != len(tc.wantSkipped) {
				t.Errorf("skipped = %v, want %v", skipped, tc.wantSkipped)
			}
		})
	}
}
