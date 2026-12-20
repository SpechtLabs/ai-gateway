package endpoint_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// TestEveryEndpointRecordsWhoAsked checks that no endpoint forgets the
// session, the subagent or the client program of a request. A usage record
// without them can't be found by its conversation, and belongs to no client
// in the totals.
func TestEveryEndpointRecordsWhoAsked(t *testing.T) {
	t.Parallel()

	const (
		message  = `{"type":"message","content":[{"type":"text","text":"done"}],"usage":{"input_tokens":10,"output_tokens":5}}`
		chatted  = `{"choices":[{"message":{"role":"assistant","content":"done"}}],"usage":{"prompt_tokens":10,"completion_tokens":5}}`
		decided  = `{"answers":{"safe":true},"usage":{"input_tokens":10,"output_tokens":5}}`
		question = `{"model":"ergo","state":"a diff","questions":{"safe":"Is it safe?"}}`
	)

	cases := []struct {
		path   string
		body   string
		answer string
	}{
		{path: "/v1/messages", body: prompt("opus", `,"max_tokens":10`), answer: message},
		{path: "/messages", body: prompt("opus", `,"max_tokens":10`), answer: message},
		{path: "/v1/responses", body: `{"model":"gpt","input":"Hi."}`, answer: responded},
		{path: "/responses", body: `{"model":"gpt","input":"Hi."}`, answer: responded},
		{path: "/v1/responses/compact", body: `{"model":"gpt","input":[{"role":"user","content":"a long story"}]}`, answer: responded},
		{path: "/v1/chat/completions", body: prompt("gpt", ""), answer: chatted},
		{path: "/chat/completions", body: prompt("gpt", ""), answer: chatted},
		{path: "/v1/systemone", body: question, answer: decided},
		{path: "/systemone", body: question, answer: decided},
	}

	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			t.Parallel()

			answer := respond(http.StatusOK, "application/json", tc.answer)
			fleet := newFleet(answer, answer, func(settings *config.Config) {
				for name, upstream := range settings.Upstreams {
					ergo := priced("ergo", name+"-ergo")
					ergo.Formats = []string{"systemone"}
					upstream.Models = append(upstream.Models, ergo)
					settings.Upstreams[name] = upstream
				}

				settings.Models = append(settings.Models, config.Model{Name: "ergo"})
			})

			request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, tc.path, strings.NewReader(tc.body))
			request.Header.Set("Authorization", "Bearer eva")
			request.Header.Set("User-Agent", "claude-cli/2.1.345 (external, cli)")
			request.Header.Set("X-Claude-Code-Session-Id", "session-1")
			request.Header.Set("X-Claude-Code-Agent-Id", "agent-1")

			recorder := httptest.NewRecorder()
			fleet.handler.ServeHTTP(recorder, request)

			if recorder.Code != http.StatusOK {
				t.Fatalf("status %d: %s", recorder.Code, recorder.Body)
			}

			settlements := fleet.store.Settlements()
			if len(settlements) != 1 {
				t.Fatalf("%d settlements", len(settlements))
			}

			event := settlements[0].Event
			if event.Session != "session-1" || event.Agent != "agent-1" || event.Client != "claude-code" || event.ClientVersion != "2.1.345" {
				t.Errorf("the record has session %q, agent %q, client %q %q", event.Session, event.Agent, event.Client, event.ClientVersion)
			}

			if event.User != "test:eva" || event.Endpoint == "" || event.Cost == 0 {
				t.Errorf("the record has user %q, endpoint %q and cost %d", event.User, event.Endpoint, event.Cost)
			}
		})
	}
}

// TestStreamThatJustEnds checks a stream the provider drops in the middle of
// an answer, without an error and without its last events. The client can't
// be told with a status anymore, so it gets an error event, and the record
// says that the answer is incomplete.
func TestStreamThatJustEnds(t *testing.T) {
	t.Parallel()

	gateway := newGateway(t, streaming(cut(started+delta, 4096)))

	recorder := gateway.post(t, "other", prompt("opus", `,"stream":true`))
	if got := recorder.Body.String(); !strings.HasPrefix(got, started+delta) || !strings.Contains(got[len(started+delta):], "error") {
		t.Errorf("the client isn't told that the answer broke off: %q", got)
	}

	settled := gateway.store.Settlements()
	if len(settled) != 1 {
		t.Fatalf("%d settlements", len(settled))
	}

	event := settled[0].Event
	if event.Kind != state.KindPartial || event.Error == "" || event.Cost == 0 {
		t.Errorf("recorded as %q with error %q and cost %d, want a partial answer that is paid for", event.Kind, event.Error, event.Cost)
	}
}

// TestStrangersLeaveNoTrace checks that a request without a valid sign-in
// reaches neither the shared state nor a provider. Nobody can fill the usage
// tables or spend somebody's budget without signing in.
func TestStrangersLeaveNoTrace(t *testing.T) {
	t.Parallel()

	answer := respond(http.StatusOK, "application/json", responded)
	fleet := newFleet(answer, answer, nil)

	for _, token := range []string{"", "Bearer sk-1234", "Bearer nobody"} {
		request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/responses", strings.NewReader(`{"model":"gpt","input":"Hi.","metadata":{"cost":1000}}`))
		if token != "" {
			request.Header.Set("Authorization", token)
		}

		recorder := httptest.NewRecorder()
		fleet.handler.ServeHTTP(recorder, request)

		if recorder.Code != http.StatusUnauthorized {
			t.Errorf("%q: status %d", token, recorder.Code)
		}
	}

	if starts, settled, calls := len(fleet.store.Starts()), len(fleet.store.Settlements()), len(fleet.a.Calls())+len(fleet.b.Calls()); starts+settled+calls != 0 {
		t.Errorf("%d starts, %d settlements and %d calls to a provider", starts, settled, calls)
	}
}

// TestCountingTokensIsFree checks that Claude Code can count tokens, and that
// counting neither costs anything nor shows up as a request.
func TestCountingTokensIsFree(t *testing.T) {
	t.Parallel()

	answer := respond(http.StatusOK, "application/json", `{"input_tokens":12}`)
	fleet := newFleet(answer, answer, nil)

	recorder := fleet.post(t.Context(), "/v1/messages/count_tokens", prompt("opus", ""))
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"input_tokens":12`) {
		t.Fatalf("status %d: %s", recorder.Code, recorder.Body)
	}

	for _, settlement := range fleet.store.Settlements() {
		if settlement.Event.Cost != 0 {
			t.Errorf("counting cost %d", settlement.Event.Cost)
		}
	}
}
