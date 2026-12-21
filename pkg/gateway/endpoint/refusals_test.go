package endpoint_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/provider"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// A path nobody serves is answered without a sign-in, so the answer names no
// format, no version and no model.
func TestUnknownPathSaysNothing(t *testing.T) {
	t.Parallel()

	fleet := newFleet(respond(200, "application/json", answered), respond(200, "application/json", answered), func(*config.Config) {})

	for _, path := range []string{"/v1/embeddings", "/", "/v1", "/v2/messages/x"} {
		recorder := httptest.NewRecorder()
		fleet.handler.ServeHTTP(recorder, httptest.NewRequestWithContext(t.Context(), http.MethodPost, path, strings.NewReader("{}")))

		if recorder.Code != http.StatusNotFound {
			t.Errorf("%s = %d", path, recorder.Code)
		}

		for _, name := range []string{"/v1", "messages", "responses", "completions", "systemone", "models", "opus", "gpt"} {
			if strings.Contains(recorder.Body.String(), name) {
				t.Errorf("%s: the answer names %q: %s", path, name, recorder.Body)
			}
		}
	}
}

// Every way the gateway says no has a code that programs can match on, in
// the header and in the body of each format. A request that is refused
// before it starts leaves no usage event, so it is counted instead, once.
func TestRefusalsHaveACodeAndAreCounted(t *testing.T) {
	t.Parallel()

	verdict := func(answer state.Started) func(state.Start) (state.Started, humane.Error) {
		return func(state.Start) (state.Started, humane.Error) { return answer, nil }
	}
	dead := func(context.Context, provider.Call) (*provider.Response, humane.Error) {
		return nil, humane.Wrap(errors.New("connection refused"), "It didn't answer.", "Check it.")
	}
	spent := state.Started{Verdict: state.VerdictBudget, Budgets: []state.BudgetState{{Name: "weekly", Spent: 100, Limit: 100}}}

	cases := []struct {
		name       string
		path       string
		body       string
		token      string
		start      func(state.Start) (state.Started, humane.Error)
		a          answerFunc
		wantStatus int
		wantCode   protocol.Code
		wantSide   state.Side
		wantEvent  bool
	}{
		{name: "no token", path: "/v1/responses", body: ask("gpt", ""), token: "-", wantStatus: 401, wantCode: protocol.CodeSignIn, wantSide: state.SideRequest},
		{name: "a wrong token", path: "/v1/messages", body: prompt("opus", ""), token: "nobody", wantStatus: 401, wantCode: protocol.CodeSignIn, wantSide: state.SideRequest},
		{name: "no such path", path: "/v1/embeddings", body: `{}`, wantStatus: 404, wantCode: protocol.CodeUnknownEndpoint, wantSide: state.SideRequest},
		{name: "not JSON", path: "/v1/chat/completions", body: `{"model":`, wantStatus: 400, wantCode: protocol.CodeInvalidRequest, wantSide: state.SideRequest},
		{name: "an unknown model", path: "/v1/messages", body: prompt("nothing", ""), wantStatus: 404, wantCode: protocol.CodeUnknownModel, wantSide: state.SideRequest},
		{name: "a model in a format nobody offers", path: "/v1/systemone", body: ask("opus", ""), wantStatus: 400, wantCode: protocol.CodeUnsupportedByModel, wantSide: state.SideRequest},
		{name: "blocked", path: "/v1/responses", body: ask("gpt", ""), start: verdict(state.Started{Verdict: state.VerdictBlocked}), wantStatus: 403, wantCode: protocol.CodeBlocked, wantSide: state.SideRule},
		{name: "budget used up", path: "/v1/messages", body: prompt("opus", ""), start: verdict(spent), wantStatus: 429, wantCode: protocol.CodeBudget, wantSide: state.SideRule},
		{name: "too many at once", path: "/v1/responses", body: ask("gpt", ""), start: verdict(state.Started{Verdict: state.VerdictBusy}), wantStatus: 429, wantCode: protocol.CodeConcurrency, wantSide: state.SideRule},
		{name: "shared quota full", path: "/v1/responses", body: ask("gpt", ""), start: verdict(state.Started{Verdict: state.VerdictFull, RetryAfter: 3}), wantStatus: 429, wantCode: protocol.CodeQuotaFull, wantSide: state.SideRule},
		{name: "state away", path: "/v1/responses", body: ask("gpt", ""), start: verdict(state.Started{Verdict: state.VerdictRebuilding}), wantStatus: 503, wantCode: protocol.CodeStateUnavailable, wantSide: state.SideGateway},
		// These reached a provider, so a usage event tells of them and the
		// count must not.
		{
			name: "the provider's own error", path: "/v1/messages", body: prompt("opus", ""), a: respond(400, "application/json", `{"type":"error","error":{"type":"invalid_request_error","message":"no"}}`),
			wantStatus: 400, wantCode: protocol.CodeUpstreamError, wantEvent: true,
		},
		{
			name: "nobody answered", path: "/v1/messages", body: prompt("opus", ""), a: dead,
			wantStatus: 502, wantCode: protocol.CodeUpstreamFailed, wantEvent: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			a := tc.a
			if a == nil {
				a = respond(200, "application/json", answered)
			}

			fleet := newFleet(a, a, func(settings *config.Config) { settings.Failover = config.Failover{} })
			fleet.store.StartFunc = tc.start

			request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, tc.path, strings.NewReader(tc.body))
			if tc.token != "-" {
				request.Header.Set("Authorization", "Bearer "+cmpOr(tc.token, "eva"))
			}

			recorder := httptest.NewRecorder()
			fleet.handler.ServeHTTP(recorder, request)

			if recorder.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d: %s", recorder.Code, tc.wantStatus, recorder.Body)
			}

			if got := recorder.Header().Get(protocol.ErrorHeader); got != string(tc.wantCode) {
				t.Errorf("header = %q, want %q", got, tc.wantCode)
			}

			if got := gjson.Get(recorder.Body.String(), "error.aigw_code").String(); tc.wantCode != protocol.CodeUpstreamError && got != string(tc.wantCode) {
				t.Errorf("code in the body = %q, want %q: %s", got, tc.wantCode, recorder.Body)
			}

			if flushErr := fleet.refusals.Flush(t.Context()); flushErr != nil {
				t.Fatal(flushErr.Display())
			}

			counted, events := fleet.counted.Counted, len(fleet.store.Settlements())

			switch {
			case tc.wantEvent && (len(counted) != 0 || events != 1):
				t.Errorf("counted %+v next to %d events, want the event only", counted, events)
			case !tc.wantEvent && (events != 0 || len(counted) != 1 || counted[0].Count != 1 || counted[0].Side != tc.wantSide || counted[0].Code != string(tc.wantCode)):
				t.Errorf("counted %+v next to %d events, want one %s refusal with the code %q and no event", counted, events, tc.wantSide, tc.wantCode)
			}
		})
	}
}
