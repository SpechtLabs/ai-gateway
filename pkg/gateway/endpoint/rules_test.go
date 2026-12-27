package endpoint_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/guard/policy/policytest"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// bestIs answers the name `best` with a model.
func bestIs(model string) string {
	return "policy test.models: GatewayModel@1\n\nmatch model.name {\n  \"best\" => serve(reason: best_today, as: \"" + model + "\")\n" +
		"  like \"*\" => route(reason: every_model, via: [Step(upstream: \"a\")])\n}\n"
}

// A rule can answer a name with another model from one day to the next. A
// session keeps the model its name stood for when it started: a model that
// changes in the middle of a conversation can't read what the other one
// wrote. The usage says both names.
func TestSessionKeepsTheModelOfItsName(t *testing.T) {
	t.Parallel()

	fleet := newRuledFleet(respond(200, "application/json", answered), nil, func(settings *config.Config) {
		settings.Models = append(settings.Models, config.Model{Name: "sonnet"})
		for name, upstream := range settings.Upstreams {
			upstream.Models = append(upstream.Models, priced("sonnet", name+"-sonnet"))
			settings.Upstreams[name] = upstream
		}
	}, []string{bestIs("opus")})

	send := func(session string) state.Event {
		t.Helper()

		request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/messages", strings.NewReader(prompt("best", "")))
		request.Header.Set("Authorization", "Bearer eva")
		request.Header.Set("X-Claude-Code-Session-Id", session)

		recorder := httptest.NewRecorder()
		fleet.handler.ServeHTTP(recorder, request)

		if recorder.Code != http.StatusOK {
			t.Fatalf("answer = %d %s", recorder.Code, recorder.Body)
		}

		settled := fleet.store.Settlements()

		return settled[len(settled)-1].Event
	}

	if first := send("monday"); first.Model != "opus" || first.RequestedModel != "best" || first.Trace.Renamed.Code != state.ReasonAlias {
		t.Fatalf("the first request ran as %q for %q, renamed by %+v", first.Model, first.RequestedModel, first.Trace.Renamed)
	}

	// The rule changes while the session goes on.
	fleet.rules.Use(policytest.Set(t, bestIs("sonnet"), policytest.Everyone, policytest.AnyFormat))

	kept := send("monday")
	if kept.Model != "opus" || kept.RequestedModel != "best" || kept.Trace.Renamed != (state.Reason{Code: state.ReasonAliasSession, Name: "opus"}) {
		t.Errorf("the running session ran as %q for %q, renamed by %+v; want it to keep opus", kept.Model, kept.RequestedModel, kept.Trace.Renamed)
	}

	if fresh := send("tuesday"); fresh.Model != "sonnet" || fresh.Trace.Renamed.Code != state.ReasonAlias {
		t.Errorf("a new session ran as %q, renamed by %+v; want the model the rule names now", fresh.Model, fresh.Trace.Renamed)
	}
}

// Rules that can't be evaluated might forbid the request, so nothing is
// sent. The client gets an error in its own format that names no rule, no
// file and no upstream.
func TestFailedPoliciesRefuseInTheClientsFormat(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name, path, body string
		// message is where the format has the text of an error.
		message string
	}{
		{name: "messages", path: "/v1/messages", body: prompt("opus", ""), message: "error.message"},
		{name: "responses", path: "/v1/responses", body: ask("gpt", ""), message: "error.message"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			fleet := newFleet(respond(200, "application/json", answered), nil, nil)

			// A context that has ended fails every evaluation.
			ended, cancel := context.WithCancel(t.Context())
			cancel()

			answer := fleet.post(ended, tc.path, tc.body)
			if answer.Code != http.StatusServiceUnavailable || answer.Header().Get(protocol.ErrorHeader) != string(protocol.CodePolicyUnavailable) {
				t.Fatalf("answer = %d %s %s, want 503 %s", answer.Code, answer.Header().Get(protocol.ErrorHeader), answer.Body, protocol.CodePolicyUnavailable)
			}

			if len(fleet.a.Calls())+len(fleet.b.Calls()) != 0 || len(fleet.store.Settlements()) != 0 {
				t.Error("a request went on without its rules")
			}

			text := gjson.Get(answer.Body.String(), tc.message).String()
			if text == "" {
				t.Fatalf("no message at %s in %s", tc.message, answer.Body)
			}

			for _, inner := range []string{"sigil", "Gateway", "canceled", "upstream", " a ", "test.access"} {
				if strings.Contains(answer.Body.String(), inner) {
					t.Errorf("the answer names %q: %s", inner, answer.Body)
				}
			}
		})
	}
}
