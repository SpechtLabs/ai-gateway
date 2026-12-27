package endpoint_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/gateway/endpoint"
	"github.com/spechtlabs/ai-gateway/pkg/gateway/refused"
	"github.com/spechtlabs/ai-gateway/pkg/guard/retention"
	"github.com/spechtlabs/ai-gateway/pkg/identity"
	"github.com/spechtlabs/ai-gateway/pkg/state"
	statemocks "github.com/spechtlabs/ai-gateway/pkg/state/mocks"
)

// denying is a request policy that refuses everybody.
type denying struct{}

func (denying) Check(context.Context, endpoint.Facts) ([]state.Finding, humane.Error, humane.Error) {
	return nil, humane.New("Fable is for the research team only.", "Use another model."), nil
}

// TestDenials reads the record of a request the gateway refused before it
// started: who, what for, and the reason with its numbers.
func TestDenials(t *testing.T) {
	t.Parallel()

	budgets := func(verdict state.Verdict) func(state.Start) (state.Started, humane.Error) {
		return func(state.Start) (state.Started, humane.Error) { return state.Started{Verdict: verdict}, nil }
	}

	cases := []struct {
		name, who, model string
		proof            retention.Level
		start            func(state.Start) (state.Started, humane.Error)
		rules            endpoint.Rules
		wantStatus       int
		// wantNone means that nothing is recorded.
		wantNone     bool
		wantUser     string
		want         state.Reason
		wantSentence string
		// wantSkipped is an upstream that says why it was left out.
		wantSkipped state.ReasonCode
	}{
		{name: "a served request leaves no record", who: "engineer", model: "opus", wantStatus: 200, wantNone: true},
		{name: "nobody in particular leaves none", who: "stranger", model: "opus", wantStatus: 401, wantNone: true},
		{name: "a model nobody granted", who: "other", model: "fable", proof: retention.LevelNone, wantStatus: 403, wantUser: "test:ole",
			want: state.Reason{Code: state.ReasonRefusedAccess, Name: "fable"}, wantSentence: `No rule of the policy about access grants the person a model group with "fable".`},
		{name: "an alias of such a model says how the name became it", who: "other", model: "best", proof: retention.LevelNone, wantStatus: 403, wantUser: "test:ole",
			want: state.Reason{Code: state.ReasonRefusedAccess, Name: "fable"}},
		{name: "no upstream is proven to keep nothing", who: "engineer", model: "fable", wantStatus: 403, wantUser: "test:eva",
			want: state.Reason{Code: state.ReasonRefusedNoUpstream, Name: "retention_unproven"}, wantSkipped: state.ReasonRetention},
		{name: "a rule of the policy", who: "engineer", model: "opus", rules: denying{}, wantStatus: 403, wantUser: "test:eva",
			want:         state.Reason{Code: state.ReasonRefusedPolicy, Name: "Fable is for the research team only."},
			wantSentence: "A rule of the request policy refused it: Fable is for the research team only."},
		// A used-up budget has its numbers, which pkg/gateway/execute tests.
		{name: "a blocked account", who: "engineer", model: "opus", start: budgets(state.VerdictBlocked), wantStatus: 403, wantUser: "test:eva",
			want: state.Reason{Code: state.ReasonRefusedBlocked}},
		{name: "too many requests at once", who: "engineer", model: "opus", start: budgets(state.VerdictBusy), wantStatus: 429, wantUser: "test:eva",
			want: state.Reason{Code: state.ReasonRefusedBusy}},
		{name: "an unknown model", who: "engineer", model: "nothing", wantStatus: 404, wantUser: "test:eva",
			want: state.Reason{Code: state.ReasonRefusedOther, Name: "unknown_model"}, wantSentence: `The gateway refused the request with the error "unknown_model".`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			denials := &statemocks.Denials{}
			recorder := refused.NewRecorder(denials)
			options := []endpoint.Option{endpoint.WithDenials(recorder)}

			if tc.rules != nil {
				options = append(options, endpoint.WithRules(tc.rules))
			}

			gateway := newGateway(t, respond(200, "application/json", messagesAnswer), options...)
			gateway.store.StartFunc = tc.start

			if tc.proof != "" {
				gateway.prove(tc.proof)
			}

			got := gateway.post(t, tc.who, prompt(tc.model, ""))
			if got.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d: %s", got.Code, tc.wantStatus, got.Body.String())
			}

			// The record is handed over after the error is written.
			recorder.Wait(t.Context())

			waiting, _ := denials.WaitingDenials(t.Context(), 10)
			if tc.wantNone {
				if len(waiting) != 0 {
					t.Errorf("a refusal was recorded: %+v", waiting)
				}

				return
			}

			if len(waiting) != 1 {
				t.Fatalf("%d refusals were recorded, want 1", len(waiting))
			}

			denial := waiting[0].Denial
			if denial.RequestID != got.Header().Get("X-Aigw-Request-Id") || denial.User != tc.wantUser || denial.Status != tc.wantStatus || denial.RequestedModel != tc.model || denial.At.IsZero() || denial.Endpoint != "/v1/messages" {
				t.Errorf("the record = %+v, want the ID of the answer, the person, the status and the model", denial)
			}

			if denial.Trace.Refused != tc.want {
				t.Errorf("refused = %+v, want %+v", denial.Trace.Refused, tc.want)
			}

			if tc.wantSentence != "" && denial.Trace.Refused.Sentence() != tc.wantSentence {
				t.Errorf("sentence = %q, want %q", denial.Trace.Refused.Sentence(), tc.wantSentence)
			}

			if tc.model == "best" && denial.Trace.Renamed.Code != state.ReasonAlias {
				t.Errorf("renamed = %+v, want the alias", denial.Trace.Renamed)
			}

			if tc.wantSkipped != "" && (len(denial.Trace.Candidates) != 1 || denial.Trace.Candidates[0].Reason.Code != tc.wantSkipped || denial.Trace.Candidates[0].Upstream != "main") {
				t.Errorf("candidates = %+v, want the upstream with %q", denial.Trace.Candidates, tc.wantSkipped)
			}

			// Nothing of the prompt is in the record.
			if record := strings.Join([]string{denial.Trace.Refused.Name, denial.Trace.Refused.Detail, denial.Error}, " "); strings.Contains(record, promptMarker) {
				t.Errorf("the record holds the prompt: %s", record)
			}
		})
	}
}

// TestDenialOfADisabledAccount checks that somebody the identity provider
// disabled can still be told why, under their own ID.
func TestDenialOfADisabledAccount(t *testing.T) {
	t.Parallel()

	denials := &statemocks.Denials{}
	recording := refused.NewRecorder(denials)
	gateway := newGateway(t, respond(200, "application/json", messagesAnswer), endpoint.WithDenials(recording))
	gateway.verifier.Disabled = map[string]identity.Principal{"disabled-" + tokenMarker: {ID: "test:dora"}}

	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/messages", strings.NewReader(prompt("opus", "")))
	request.Header.Set("Authorization", "Bearer disabled-"+tokenMarker)

	recorder := httptest.NewRecorder()
	gateway.handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusForbidden {
		t.Fatalf("status = %d: %s", recorder.Code, recorder.Body.String())
	}

	recording.Wait(t.Context())

	waiting, _ := denials.WaitingDenials(t.Context(), 10)
	if len(waiting) != 1 || waiting[0].Denial.User != "test:dora" || waiting[0].Denial.Trace.Refused.Code != state.ReasonRefusedDeactivated {
		t.Errorf("recorded = %+v, want the refusal of the disabled account under its ID", waiting)
	}
}
