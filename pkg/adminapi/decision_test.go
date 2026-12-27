package adminapi

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/state"
	"github.com/spechtlabs/ai-gateway/pkg/store"
)

func TestDecision(t *testing.T) {
	t.Parallel()

	traced := store.Decision{
		User: "entra:user-1", RequestedModel: "fast", Model: "sonnet",
		Trace: &state.Trace{
			Renamed: state.Reason{Code: state.ReasonAlias, Name: "sonnet"},
			Allowed: state.Reason{Code: state.ReasonGrantRule, Name: "claude-*", Detail: "access/main.sigil:9 (engineering)"},
			Candidates: []state.TraceCandidate{
				{Upstream: "bedrock", ModelID: "sonnet-at-bedrock", Outcome: state.OutcomeSkipped, Reason: state.Reason{Code: state.ReasonQuota, Used: 950, Limit: 1000, Percent: 90}},
				{Upstream: "direct", ModelID: "sonnet-direct", Outcome: state.OutcomeCalled, Reason: state.Reason{Code: state.ReasonOverflow}},
			},
			Calls: []state.TraceCall{
				{Upstream: "direct", ModelID: "sonnet-direct", Format: "messages", Status: 529, Error: state.FailureServer, DurationMillis: 40, Next: state.Reason{Code: state.ReasonRetry, Detail: "server_error"}},
				{Upstream: "direct", ModelID: "sonnet-direct", Format: "messages", Status: 200, FirstByteMillis: 300, DurationMillis: 2100, RequestID: "req_provider"},
			},
			Changes: []state.Reason{{Code: state.ReasonParameterDropped, Name: "top_k"}},
			Budgets: []state.TraceBudget{{Name: "weekly", Reserved: 5000, Settled: 4200}},
		},
	}
	old := store.Decision{User: "entra:user-1", RequestedModel: "sonnet", Model: "sonnet", Tried: []state.Attempt{{Upstream: "direct", Status: 200, Millis: 120}}}
	listless := store.Decision{User: "entra:user-1", RequestedModel: "sonnet", Model: "sonnet", Calls: 2,
		Last: state.TraceCall{Upstream: "direct", ModelID: "sonnet-direct", Status: 200, FirstByteMillis: 80, DurationMillis: 900, RequestID: "req_old"}}
	lost := store.Decision{User: "entra:user-1", RequestedModel: "sonnet", Model: "sonnet", Last: state.TraceCall{Upstream: "direct"}}
	foreign := store.Decision{User: "entra:someone-else", RequestedModel: "sonnet", Model: "sonnet"}

	refused := state.Denial{
		RequestID: "refused", User: "entra:user-1", RequestedModel: "best", Model: "fable", Status: 429, Error: "budget_exhausted",
		Trace: state.Trace{
			Renamed: state.Reason{Code: state.ReasonAlias, Name: "fable"},
			Refused: state.Reason{Code: state.ReasonRefusedBudget, Name: "weekly", Used: 40_000_000, Limit: 40_000_000},
		},
	}
	unserved := state.Denial{
		RequestID: "unserved", User: "entra:someone-else", RequestedModel: "fable", Model: "fable", Status: 403, Error: "retention_unproven",
		Trace: state.Trace{
			Refused:    state.Reason{Code: state.ReasonRefusedNoUpstream, Name: "retention_unproven"},
			Candidates: []state.TraceCandidate{{Upstream: "bedrock", Outcome: state.OutcomeSkipped, Reason: state.Reason{Code: state.ReasonRetention}}},
		},
	}

	cases := []struct {
		name, caller, id string
		wantStatus       int
		check            func(t *testing.T, decision v1alpha1.Decision)
	}{
		{name: "the owner reads every part", caller: "user-1", id: "traced", wantStatus: http.StatusOK, check: func(t *testing.T, decision v1alpha1.Decision) {
			t.Helper()

			if decision.Renamed == nil || decision.Renamed.Code != "alias" || decision.Allowed == nil || decision.Allowed.Sentence != `The rule at access/main.sigil:9 (engineering) grants "claude-*", which covers the model.` {
				t.Errorf("renamed = %+v, allowed = %+v", decision.Renamed, decision.Allowed)
			}

			skipped := decision.Candidates[0]
			if skipped.Outcome != "skipped" || skipped.RunsAs != "sonnet-at-bedrock" || skipped.Reason.Sentence != "Its quota is at 950 of 1000 tokens a minute, and with this request it would pass the mark of 90%." {
				t.Errorf("the skipped candidate = %+v, %+v", skipped, skipped.Reason)
			}

			first, last := decision.Attempts[0], decision.Attempts[1]
			if first.Next == nil || first.Next.Code != "retry" || first.Error != "server_error" || last.Next != nil || last.ProviderRequestID != "req_provider" || last.FirstByteMillis != 300 {
				t.Errorf("attempts = %+v, %+v", first, last)
			}

			if len(decision.Changes) != 1 || decision.Changes[0].Sentence != `The parameter "top_k" was left out, because the upstream rejects it.` {
				t.Errorf("changes = %+v", decision.Changes)
			}

			if len(decision.Budgets) != 1 || decision.Budgets[0] != (v1alpha1.DecisionBudget{Name: "weekly", ReservedMicros: 5000, SettledMicros: 4200}) {
				t.Errorf("budgets = %+v", decision.Budgets)
			}
		}},
		{name: "a viewer reads other people's", caller: "viewer-1", id: "foreign", wantStatus: http.StatusOK},
		{name: "an admin reads other people's", caller: "admin-1", id: "foreign", wantStatus: http.StatusOK},
		// Not a 403: that would say the request exists.
		{name: "nobody else's exists for a person", caller: "user-1", id: "foreign", wantStatus: http.StatusNotFound},
		{name: "an unknown request", caller: "admin-1", id: "nothing", wantStatus: http.StatusNotFound},
		{name: "a request from before traces has its calls", caller: "user-1", id: "old", wantStatus: http.StatusOK, check: func(t *testing.T, decision v1alpha1.Decision) {
			t.Helper()

			if decision.Candidates == nil || len(decision.Candidates) != 0 || len(decision.Attempts) != 1 || decision.Attempts[0].DurationMillis != 120 {
				t.Errorf("decision = %+v", decision)
			}
		}},
		// An older gateway counted the calls of an event and listed none.
		{name: "an answered request without a list of calls has its last one", caller: "user-1", id: "listless", wantStatus: http.StatusOK, check: func(t *testing.T, decision v1alpha1.Decision) {
			t.Helper()

			want := v1alpha1.DecisionAttempt{Upstream: "direct", ModelID: "sonnet-direct", Status: 200, FirstByteMillis: 80, DurationMillis: 900, ProviderRequestID: "req_old"}
			if len(decision.Attempts) != 1 || decision.Attempts[0] != want {
				t.Errorf("attempts = %+v, want %+v", decision.Attempts, want)
			}
		}},
		{name: "a request whose replica died called nobody that anyone knows", caller: "user-1", id: "lost", wantStatus: http.StatusOK, check: func(t *testing.T, decision v1alpha1.Decision) {
			t.Helper()

			if len(decision.Attempts) != 0 {
				t.Errorf("attempts = %+v, want none", decision.Attempts)
			}
		}},
		// A refused request has no event. Its record answers under the
		// same address.
		{name: "a refused request says why", caller: "user-1", id: "refused", wantStatus: http.StatusOK, check: func(t *testing.T, decision v1alpha1.Decision) {
			t.Helper()

			if decision.Refused == nil || decision.Refused.Code != "refused_budget" || decision.Refused.Sentence != `The budget "weekly" is used up: $40.00 of $40.00.` {
				t.Errorf("refused = %+v", decision.Refused)
			}

			if decision.Status != 429 || decision.Error != "budget_exhausted" || decision.RequestedModel != "best" || decision.Model != "fable" || decision.Renamed == nil {
				t.Errorf("decision = %+v, want the status, the error and the model", decision)
			}

			if decision.Candidates == nil || decision.Attempts == nil || len(decision.Attempts) != 0 {
				t.Errorf("candidates = %v, attempts = %v, want empty lists", decision.Candidates, decision.Attempts)
			}
		}},
		{name: "an admin reads why every provider was left out", caller: "admin-1", id: "unserved", wantStatus: http.StatusOK, check: func(t *testing.T, decision v1alpha1.Decision) {
			t.Helper()

			if len(decision.Candidates) != 1 || decision.Candidates[0].Outcome != "skipped" || decision.Candidates[0].Reason.Code != "no_retention_proof" && decision.Candidates[0].Reason.Sentence == "" {
				t.Errorf("candidates = %+v", decision.Candidates)
			}
		}},
		{name: "nobody else's refusal exists for a person", caller: "user-1", id: "unserved", wantStatus: http.StatusNotFound},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			test := newWorld()
			test.stored.Refused = map[string]state.Denial{"refused": refused, "unserved": unserved}
			test.stored.Decisions = map[string]store.Decision{"traced": traced, "old": old, "foreign": foreign, "listless": listless, "lost": lost}

			status, body := send(t, test.handler, tc.caller, http.MethodGet, "/api/v1/usage/events/"+tc.id+"/decision", "", nil)
			if status != tc.wantStatus {
				t.Fatalf("status = %d, want %d: %s", status, tc.wantStatus, body)
			}

			if tc.check == nil {
				return
			}

			var decision v1alpha1.Decision
			if decodeErr := json.Unmarshal([]byte(body), &decision); decodeErr != nil {
				t.Fatal(decodeErr)
			}

			tc.check(t, decision)
		})
	}
}
