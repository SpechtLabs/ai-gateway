package endpoint_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/provider"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

const (
	claudeCodeID = `"metadata":{"user_id":"{\"device_id\":\"d\",\"session_id\":\"s\"}"}`
	advisor      = `{"type":"advisor_20260301","name":"advisor","model":"opus"}`
	readTool     = `{"name":"Read","input_schema":{"type":"object"}}`

	metadataRefused = `{"type":"error","error":{"type":"invalid_request_error","message":"Request metadata contains a value that violates the regular expression."}}`
	strictRefused   = `{"type":"error","error":{"type":"invalid_request_error","message":"tools.0.custom.strict: Extra inputs are not permitted"}}`
	betaRefused     = `{"type":"error","error":{"type":"invalid_request_error","message":"invalid beta flag"}}`
	promptTooLong   = `{"type":"error","error":{"type":"invalid_request_error","message":"prompt is too long: 1000001 tokens > 1000000 maximum"}}`
)

func onBedrock(settings *config.Config) {
	upstream := settings.Upstreams["a"]
	upstream.Type = config.UpstreamBedrock
	settings.Upstreams["a"] = upstream
}

// Agents send with every request what only the vendor's own API takes.
func TestWhatAnUpstreamDoesNotHaveIsLeftOut(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		kind    config.UpstreamType
		more    string
		body    string
		status  int
		path    string
		want    string
		dropped []string
	}{
		{name: "Claude Code's ID on Bedrock", kind: config.UpstreamBedrock, more: `,` + claudeCodeID, path: "metadata", dropped: []string{"metadata"}},
		{name: "a plain ID on Bedrock", kind: config.UpstreamBedrock, more: `,"metadata":{"user_id":"abc-123"}`, path: "metadata.user_id", want: `"abc-123"`},
		{name: "a long ID on Bedrock", kind: config.UpstreamBedrock, more: `,"metadata":{"user_id":"` + strings.Repeat("a", 257) + `"}`, path: "metadata", dropped: []string{"metadata"}},
		{name: "Claude Code's ID on Foundry", kind: config.UpstreamFoundry, more: `,` + claudeCodeID, path: "metadata.user_id", want: `"{\"device_id\":\"d\",\"session_id\":\"s\"}"`},
		{name: "the advisor on Bedrock", kind: config.UpstreamBedrock, more: `,"tools":[` + readTool + `,` + advisor + `]`, path: "tools", want: `[` + readTool + `]`, dropped: []string{"tools.advisor_20260301"}},
		{name: "the advisor on Foundry", kind: config.UpstreamFoundry, more: `,"tools":[` + advisor + `]`, path: "tools", dropped: []string{"tools.advisor_20260301"}},
		{name: "the advisor at Anthropic", kind: config.UpstreamAnthropic, more: `,"tools":[` + advisor + `]`, path: "tools", want: `[` + advisor + `]`},
		{
			name: "the advisor's cache point", kind: config.UpstreamBedrock, path: "tools",
			more:    `,"tools":[` + readTool + `,{"type":"advisor_20260301","name":"advisor","model":"opus","cache_control":{"type":"ephemeral"}}]`,
			want:    `[{"name":"Read","input_schema":{"type":"object"},"cache_control":{"type":"ephemeral"}}]`,
			dropped: []string{"tools.advisor_20260301"},
		},
		{
			name: "earlier advice", kind: config.UpstreamBedrock, path: "messages.#.content",
			body: `{"model":"opus","messages":[{"role":"user","content":"a"},{"role":"assistant","content":[{"type":"server_tool_use","id":"s","name":"advisor","input":{}},` +
				`{"type":"advisor_tool_result","tool_use_id":"s","content":{}},{"type":"text","text":"b"}]},{"role":"user","content":"c"}]}`,
			want: `["a",[{"type":"text","text":"b"}],"c"]`, dropped: []string{"messages.advisor_tool_result"},
		},
		{
			name: "a search nobody can run", kind: config.UpstreamBedrock, path: "tools",
			more: `,"tools":[{"type":"web_search_20250305","name":"web_search"},` + readTool + `]`, want: `[` + readTool + `]`, dropped: []string{"tools.web_search_20250305"},
		},
		{name: "a request for nothing but a search", kind: config.UpstreamBedrock, more: `,"tools":[{"type":"web_search_20250305","name":"web_search"}]`, status: 400},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			fleet := newFleet(respond(200, "application/json", answered), nil, func(settings *config.Config) {
				for name, upstream := range settings.Upstreams {
					upstream.Type = tc.kind
					settings.Upstreams[name] = upstream
				}
			})

			body := tc.body
			if body == "" {
				body = prompt("opus", tc.more)
			}

			got := fleet.post(t.Context(), "/v1/messages", body)
			if tc.status != 0 {
				if got.Code != tc.status || len(fleet.a.Calls()) != 0 {
					t.Fatalf("answer = %d %s after %d calls, want %d and no call", got.Code, got.Body, len(fleet.a.Calls()), tc.status)
				}

				return
			}

			if got.Code != 200 {
				t.Fatalf("answer = %d %s", got.Code, got.Body)
			}

			sent := fleet.a.Calls()[0].Body
			if found := gjson.GetBytes(sent, tc.path).Raw; found != tc.want || !gjson.ValidBytes(sent) {
				t.Errorf("%s = %s, want %s in %s", tc.path, found, tc.want, sent)
			}

			if dropped := fleet.store.Settlements()[0].Event.Dropped; !slices.Equal(dropped, tc.dropped) {
				t.Errorf("dropped = %q, want %q", dropped, tc.dropped)
			}
		})
	}
}

// GPT refuses Codex's collaboration tools without the marker for encrypted
// messages: "reserved for use by this model and must match the configured
// schema". Other models don't know the marker, and lose it.
func TestReservedToolsStayAsTheyAre(t *testing.T) {
	t.Parallel()

	const tools = `,"tools":[{"type":"namespace","name":"collaboration","tools":[{"type":"function","name":"followup_task",` +
		`"parameters":{"type":"object","properties":{"message":{"type":"string","encrypted":true}}}}]}]`

	for model, want := range map[string]bool{"gpt-6.1-sol": true, "glm-5.3": false} {
		t.Run(model, func(t *testing.T) {
			t.Parallel()

			fleet := newFleet(respond(200, "application/json", responded), nil, func(settings *config.Config) {
				entry := priced(model, "global."+model)
				entry.Formats = []string{"responses"}

				settings.Models = append(settings.Models, config.Model{Name: model})
				settings.Upstreams["a"] = config.Upstream{Type: config.UpstreamBedrock, Models: []config.UpstreamModel{entry}}
			})

			if got := fleet.post(t.Context(), "/v1/responses", ask(model, tools)); got.Code != 200 {
				t.Fatalf("answer = %d %s", got.Code, got.Body)
			}

			if got := strings.Contains(string(fleet.a.Calls()[0].Body), `"encrypted":true`); got != want {
				t.Errorf("the marker is there: %t, want %t in %s", got, want, fleet.a.Calls()[0].Body)
			}
		})
	}
}

// picky answers only when the request has none of the given texts, in the
// body or the header.
func picky(refusal string, texts ...string) answerFunc {
	return func(ctx context.Context, call provider.Call) (*provider.Response, humane.Error) {
		for _, text := range texts {
			if strings.Contains(string(call.Body), text) {
				return &provider.Response{Status: 400, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(refusal))}, nil
			}
		}

		return respond(200, "application/json", answered)(ctx, call)
	}
}

func TestAProvidersOwnRefusals(t *testing.T) {
	t.Parallel()

	const (
		known   = "effort-2025-11-24"
		unknown = "per-turn-control-2026-07-01"
	)

	strict := `,"tools":[{"name":"Read","strict":true,"input_schema":{"type":"object"}}]`

	cases := []struct {
		name string
		a    answerFunc
		more string
		// second is the status of a second, equal request.
		status, second int
		callsA, callsB int
		next           state.ReasonCode
		off            bool
	}{
		{name: "a strict tool", a: picky(strictRefused, `"strict"`), more: strict, status: 200, second: 200, callsA: 3, next: state.ReasonSimplified},
		{name: "an unknown beta", a: picky(betaRefused, unknown), status: 200, second: 200, callsA: 3, next: state.ReasonSimplified},
		{name: "nothing helps", a: respond(400, "application/json", betaRefused), status: 200, second: 200, callsA: 4, callsB: 2, next: state.ReasonSimplified},
		{name: "another way to say it", a: respond(400, "application/json", metadataRefused), more: strict, status: 200, second: 200, callsA: 4, callsB: 2, next: state.ReasonSimplified},
		{name: "the request's own fault", a: respond(400, "application/json", promptTooLong), status: 400, second: 400, callsA: 2, next: state.ReasonStoppedFinal},
		{name: "failover is off", a: respond(400, "application/json", betaRefused), status: 400, second: 400, callsA: 4, next: state.ReasonSimplified, off: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			fleet := newFleet(tc.a, respond(200, "application/json", answered), func(settings *config.Config) {
				onBedrock(settings)

				if tc.off {
					upstream := settings.Upstreams["a"]
					upstream.Failover = "off"
					settings.Upstreams["a"] = upstream
				}
			})

			var bodies []string

			for _, want := range []int{tc.status, tc.second} {
				request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/messages", strings.NewReader(prompt("opus", tc.more)))
				request.Header.Set("Authorization", "Bearer eva")
				request.Header.Set("Anthropic-Beta", known+","+unknown)

				recorder := httptest.NewRecorder()
				fleet.handler.ServeHTTP(recorder, request)

				if recorder.Code != want {
					t.Fatalf("answer = %d %s, want %d", recorder.Code, recorder.Body, want)
				}

				calls := fleet.a.Calls()
				bodies = append(bodies, string(calls[len(calls)-1].Body))
			}

			if a, b := len(fleet.a.Calls()), len(fleet.b.Calls()); a != tc.callsA || b != tc.callsB {
				t.Errorf("calls = %d and %d, want %d and %d", a, b, tc.callsA, tc.callsB)
			}

			// The provider's cache needs the same bytes on every turn.
			if bodies[0] != bodies[1] {
				t.Errorf("the second request differs:\n%s\n%s", bodies[0], bodies[1])
			}

			if !strings.Contains(bodies[0], known) {
				t.Errorf("the proven beta is gone: %s", bodies[0])
			}

			if next := fleet.store.Settlements()[0].Event.Trace.Calls[0].Next; next.Code != tc.next {
				t.Errorf("next = %+v, want %q", next, tc.next)
			}
		})
	}
}

// GPT that reasons refuses tools in Chat Completions, and the old name of the
// output limit: "Unsupported parameter: 'max_tokens' is not supported with
// this model."
func TestChatWithGPT(t *testing.T) {
	t.Parallel()

	const (
		tools = `,"tools":[{"type":"function","function":{"name":"read","parameters":{"type":"object"}}}]`
		limit = `,"max_tokens":32000`
	)

	cases := []struct {
		name, model, more string
		path, want        string
		gone              string
	}{
		{name: "tools go as Responses", model: "gpt-6-luna", more: tools + limit, path: "max_output_tokens", want: "32000", gone: "messages"},
		{name: "plain chat stays", model: "gpt-6-luna", more: limit, path: "max_completion_tokens", want: "32000", gone: "max_tokens"},
		{name: "both names", model: "gpt-6-luna", more: limit + `,"max_completion_tokens":5`, path: "max_completion_tokens", want: "5", gone: "max_tokens"},
		{name: "another model", model: "glm-5.3", more: tools + limit, path: "max_tokens", want: "32000", gone: "input"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			fleet := newFleet(func(ctx context.Context, call provider.Call) (*provider.Response, humane.Error) {
				if call.Format == "responses" {
					return respond(200, "application/json", responded)(ctx, call)
				}

				return respond(200, "application/json", `{"choices":[{"message":{"role":"assistant","content":"done"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`)(ctx, call)
			}, nil, func(settings *config.Config) {
				entry := priced(tc.model, "global."+tc.model)
				entry.Formats = []string{"responses", "chat"}

				settings.Models = append(settings.Models, config.Model{Name: tc.model})
				settings.Upstreams["a"] = config.Upstream{Type: config.UpstreamBedrock, Models: []config.UpstreamModel{entry}}
			})

			got := fleet.post(t.Context(), "/v1/chat/completions", `{"model":"`+tc.model+`","messages":[{"role":"user","content":"hi"}]`+tc.more+`}`)
			if got.Code != 200 || gjson.Get(got.Body.String(), "choices.0.message.content").String() != "done" {
				t.Fatalf("answer = %d %s", got.Code, got.Body)
			}

			sent := fleet.a.Calls()[0].Body
			if found := gjson.GetBytes(sent, tc.path).Raw; found != tc.want || gjson.GetBytes(sent, tc.gone).Exists() {
				t.Errorf("%s = %s, want %s and no %s in %s", tc.path, found, tc.want, tc.gone, sent)
			}
		})
	}
}

func respondWith(status int, header http.Header, body string) answerFunc {
	return func(context.Context, provider.Call) (*provider.Response, humane.Error) {
		return &provider.Response{Status: status, Header: header.Clone(), Body: io.NopCloser(strings.NewReader(body))}, nil
	}
}

// A status alone doesn't say whose fault an error is. Bedrock and Foundry
// name it, and a request that another upstream can answer moves there.
func TestNamedErrorsMove(t *testing.T) {
	t.Parallel()

	aws := func(name string) http.Header {
		return http.Header{"Content-Type": {"application/json"}, "X-Amzn-Errortype": {name}}
	}
	plain := http.Header{"Content-Type": {"application/json"}}

	cases := []struct {
		name       string
		a          answerFunc
		wantStatus int
		wantB      int
		wantKind   state.FailureKind
	}{
		{name: "the model failed behind Bedrock", a: respondWith(424, aws("ModelErrorException"), `{"message":"The model returned an error."}`), wantStatus: 200, wantB: 1, wantKind: state.FailureServer},
		{name: "Bedrock throttles with a 400", a: respondWith(400, aws("ThrottlingException"), `{"message":"Too many requests."}`), wantStatus: 200, wantB: 1, wantKind: state.FailureRateLimit},
		{
			name: "Bedrock wants an inference profile", wantStatus: 200, wantB: 1, wantKind: state.FailureAuth,
			a: respondWith(400, aws("ValidationException"), `{"message":"Invocation of model ID a-opus with on-demand throughput isn’t supported."}`),
		},
		{
			name: "Foundry's deployment has another API", wantStatus: 200, wantB: 1, wantKind: state.FailureAuth,
			a: respondWith(400, plain, `{"error":{"code":"OperationNotSupported","message":"The operation does not work with the specified model."}}`),
		},
		{name: "Bedrock refuses the request", a: respondWith(400, aws("ValidationException"), `{"message":"max_tokens: must be at least 1"}`), wantStatus: 400},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			fleet := newFleet(tc.a, respond(200, "application/json", answered), func(settings *config.Config) {
				settings.Failover.Retries = config.FailureCounts{}
			})

			got := fleet.post(t.Context(), "/v1/messages", prompt("opus", ""))
			if got.Code != tc.wantStatus || len(fleet.b.Calls()) != tc.wantB {
				t.Fatalf("answer = %d %s after %d calls of the second upstream, want %d after %d", got.Code, got.Body, len(fleet.b.Calls()), tc.wantStatus, tc.wantB)
			}

			failures := fleet.store.Failures()
			if tc.wantKind == "" {
				if len(failures) != 0 {
					t.Errorf("failures = %+v, want none", failures)
				}

				return
			}

			if len(failures) != 1 || failures[0].Kind != tc.wantKind {
				t.Errorf("failures = %+v, want one of the kind %q", failures, tc.wantKind)
			}
		})
	}
}

// The SDKs read the message of an error from one place. A provider that
// answers in a shape of its own would leave the person with no message.
func TestErrorsComeInTheClientsShape(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		path string
		body string
		sent string
		kind string
		want string
		same bool
	}{
		{name: "Bedrock's shape for Claude Code", path: "/v1/messages", body: prompt("opus", ""), sent: `{"message":"max_tokens: must be at least 1"}`, want: "max_tokens: must be at least 1"},
		{name: "AWS's capital", path: "/v1/messages", body: prompt("opus", ""), sent: `{"Message":"Too big."}`, want: "Too big."},
		{name: "a page of HTML", path: "/v1/messages", body: prompt("opus", ""), sent: `<html><body>Bad Request</body></html>`, kind: "text/html", want: "The model provider reported an error without a message."},
		{name: "Bedrock's shape for Codex", path: "/v1/responses", body: ask("gpt", ""), sent: `{"message":"Invalid 'input'."}`, want: "Invalid 'input'."},
		{name: "Anthropic's own shape", path: "/v1/messages", body: prompt("opus", ""), sent: promptTooLong, same: true},
		{name: "OpenAI's own shape", path: "/v1/responses", body: ask("gpt", ""), sent: `{"error":{"message":"No.","type":"invalid_request_error","param":"input","code":"invalid_value"}}`, same: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			kind := tc.kind
			if kind == "" {
				kind = "application/json"
			}

			fleet := newFleet(respond(400, kind, tc.sent), nil, nil)

			got := fleet.post(t.Context(), tc.path, tc.body)
			if got.Code != 400 {
				t.Fatalf("answer = %d %s, want 400", got.Code, got.Body)
			}

			if tc.same {
				if got.Body.String() != tc.sent {
					t.Errorf("body = %s, want the provider's own bytes %s", got.Body, tc.sent)
				}

				return
			}

			if message := gjson.GetBytes(got.Body.Bytes(), "error.message").String(); message != tc.want || got.Header().Get("Content-Type") != "application/json" {
				t.Errorf("message = %q as %q in %s, want %q as JSON", message, got.Header().Get("Content-Type"), got.Body, tc.want)
			}

			if strings.HasPrefix(tc.path, "/v1/messages") && gjson.GetBytes(got.Body.Bytes(), "type").String() != "error" {
				t.Errorf("body = %s, want Anthropic's `type` of an error", got.Body)
			}
		})
	}
}
