package endpoint_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/provider"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

const messagesAnswer = `{"id":"msg_1","type":"message","role":"assistant","model":"x","content":[{"type":"text","text":"hi"}],"stop_reason":"end_turn","usage":{"input_tokens":10,"output_tokens":5}}`

// codesOf lists the codes of reasons, for a comparison.
func codesOf(reasons []state.Reason) []state.ReasonCode {
	codes := make([]state.ReasonCode, 0, len(reasons))
	for _, reason := range reasons {
		codes = append(codes, reason.Code)
	}

	return codes
}

// TestTrace reads the trace of a request as the event carries it: how the
// name became a model, what let the person in, every upstream in route
// order with its outcome, every call with what followed, and what changed.
func TestTrace(t *testing.T) {
	t.Parallel()

	good := respond(200, "application/json", messagesAnswer)
	dead := func(context.Context, provider.Call) (*provider.Response, humane.Error) {
		return nil, humane.Wrap(errors.New("connection refused"), "It didn't answer.", "Check it.")
	}
	refusing := respond(400, "application/json", `{"type":"error","error":{"type":"invalid_request_error","message":"no"}}`)

	type candidate struct {
		upstream string
		outcome  state.Outcome
		code     state.ReasonCode
	}

	// Who may use a model is a rule of the policy about access.
	everyone := state.Reason{Code: state.ReasonGrantRule, Name: "all", Detail: "a.sigil:4 (everyone)"}

	cases := []struct {
		name        string
		a, b        answerFunc
		rules       []string
		start       func(start state.Start) (state.Started, humane.Error)
		path, body  string
		wantRenamed state.ReasonCode
		wantAllowed state.Reason
		want        []candidate
		// wantNext is what followed each call, "" for nothing.
		wantNext    []state.ReasonCode
		wantChanges []state.ReasonCode
	}{
		{
			name: "the first upstream answers", a: good, path: "/v1/messages", body: prompt("opus", ""),
			wantAllowed: everyone,
			want:        []candidate{{"a", state.OutcomeCalled, state.ReasonFirst}, {"b", state.OutcomeUnused, state.ReasonNotNeeded}},
			wantNext:    []state.ReasonCode{""}, wantChanges: []state.ReasonCode{state.ReasonSealed},
		},
		{
			name: "an alias, and a request that moves after a failure", a: dead, b: good, path: "/v1/messages", body: prompt("best", ""),
			rules:       []string{"policy test.models: GatewayModel@1\n\nmatch model.name {\n  \"best\" => serve(reason: short_name, as: \"opus\")\n  like \"*\" => route(reason: every_model, via: [Step(upstream: \"a\"), Step(upstream: \"b\")])\n}\n"},
			wantRenamed: state.ReasonAlias, wantAllowed: state.Reason{Code: state.ReasonGrantRule, Name: "all", Detail: "b.sigil:4 (everyone)"},
			want:     []candidate{{"a", state.OutcomeCalled, state.ReasonFirst}, {"b", state.OutcomeCalled, state.ReasonFailover}},
			wantNext: []state.ReasonCode{state.ReasonMoved, ""}, wantChanges: []state.ReasonCode{state.ReasonSealed},
		},
		{
			name: "a full quota sends the request on", b: good, path: "/v1/messages", body: prompt("opus", ""),
			start: func(state.Start) (state.Started, humane.Error) {
				return state.Started{Verdict: state.VerdictOK, Candidate: 1, Why: map[string]state.Reason{"a": {Code: state.ReasonQuota, Used: 95, Limit: 100, Percent: 90}}}, nil
			},
			wantAllowed: everyone,
			want:        []candidate{{"a", state.OutcomeSkipped, state.ReasonQuota}, {"b", state.OutcomeCalled, state.ReasonOverflow}},
			wantNext:    []state.ReasonCode{""}, wantChanges: []state.ReasonCode{state.ReasonSealed},
		},
		{
			name: "the session's upstream comes first", b: good, path: "/v1/messages", body: prompt("opus", ""),
			start: func(state.Start) (state.Started, humane.Error) {
				return state.Started{Verdict: state.VerdictOK, Candidate: 1, Home: "b"}, nil
			},
			wantAllowed: everyone,
			want:        []candidate{{"a", state.OutcomeUnused, state.ReasonSessionElsewhere}, {"b", state.OutcomeCalled, state.ReasonSession}},
			wantNext:    []state.ReasonCode{""}, wantChanges: []state.ReasonCode{state.ReasonSealed},
		},
		{
			name: "a request the provider refuses ends there", a: refusing, path: "/v1/messages", body: prompt("opus", ""),
			wantAllowed: everyone,
			want:        []candidate{{"a", state.OutcomeCalled, state.ReasonFirst}, {"b", state.OutcomeUnused, state.ReasonNotNeeded}},
			wantNext:    []state.ReasonCode{state.ReasonStoppedFinal},
		},
		{
			name: "a grant to the person and a translation", a: good, path: "/v1/responses", body: ask("opus", ""),
			rules:       []string{"policy test.access: GatewayAccess@1\n\nwhen user.id == \"test:eva\" {\n  models(reason: her_own, groups: [\"all\"])\n}\n"},
			wantAllowed: state.Reason{Code: state.ReasonGrantRule, Name: "all", Detail: "a.sigil:4 (her_own)"},
			want:        []candidate{{"a", state.OutcomeCalled, state.ReasonFirst}, {"b", state.OutcomeUnused, state.ReasonNotNeeded}},
			wantNext:    []state.ReasonCode{""}, wantChanges: []state.ReasonCode{state.ReasonTranslated, state.ReasonMaxOutput, state.ReasonSealed},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			fleet := newRuledFleet(tc.a, tc.b, nil, tc.rules)
			fleet.store.StartFunc = tc.start
			fleet.post(t.Context(), tc.path, tc.body)

			settled := fleet.store.Settlements()
			if len(settled) != 1 || settled[0].Event.Trace == nil {
				t.Fatalf("settlements = %+v, want one with a trace", settled)
			}

			event := settled[0].Event
			trace := event.Trace

			if trace.Renamed.Code != tc.wantRenamed || trace.Allowed != tc.wantAllowed {
				t.Errorf("renamed = %+v, allowed = %+v", trace.Renamed, trace.Allowed)
			}

			got := make([]candidate, 0, len(trace.Candidates))
			for _, entry := range trace.Candidates {
				got = append(got, candidate{entry.Upstream, entry.Outcome, entry.Reason.Code})
			}

			if !slices.Equal(got, tc.want) {
				t.Errorf("candidates = %+v, want %+v", got, tc.want)
			}

			next := make([]state.ReasonCode, 0, len(trace.Calls))
			for _, call := range trace.Calls {
				next = append(next, call.Next.Code)

				if call.ModelID == "" || call.Format == "" {
					t.Errorf("a call lacks its model or format: %+v", call)
				}
			}

			if !slices.Equal(next, tc.wantNext) || len(trace.Calls) != event.Attempts {
				t.Errorf("after the calls came %q, want %q; %d calls for %d attempts", next, tc.wantNext, len(trace.Calls), event.Attempts)
			}

			if changes := codesOf(trace.Changes); !slices.Equal(changes, tc.wantChanges) {
				t.Errorf("changes = %q, want %q", changes, tc.wantChanges)
			}

			if len(trace.Budgets) != 1 || trace.Budgets[0].Name != "weekly" || trace.Budgets[0].Settled != int64(event.Cost) {
				t.Errorf("budgets = %+v for a cost of %d", trace.Budgets, event.Cost)
			}
		})
	}
}
