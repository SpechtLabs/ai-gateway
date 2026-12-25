package endpoint_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/tidwall/gjson"
	"go.opentelemetry.io/otel/attribute"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/provider"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// These tests pin down what the system this gateway replaces did, and what
// went wrong in it.

// A client names what a request belongs to with tags. They are stored with
// the usage event and on the span, after a check of each. No provider gets
// them, because a provider's client picks the headers it sends by name.
func TestTagsAreKept(t *testing.T) {
	t.Parallel()

	gateway := newGateway(t, respond(200, "application/json", answered))

	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/messages", strings.NewReader(prompt("opus", "")))
	request.Header.Set("Authorization", "Bearer engineer-"+tokenMarker)
	request.Header.Set("X-Aigw-Tags", "ci, nightly,<b>,"+strings.Repeat("x", 65))
	request.Header.Set("X-Litellm-Tags", "team-a,ci")

	recorder := httptest.NewRecorder()
	gateway.handler.ServeHTTP(recorder, request)

	want := []string{"ci", "nightly", "team-a"}

	settlements := gateway.store.Settlements()
	if recorder.Code != 200 || len(settlements) != 1 || !slices.Equal(settlements[0].Event.Tags, want) {
		t.Fatalf("answer = %d, settlements = %+v, want the tags %q", recorder.Code, settlements, want)
	}

	found := false

	for _, span := range gateway.spans.GetSpans() {
		for _, pair := range span.Attributes {
			if pair.Key == attribute.Key("aigw.tags") {
				found = slices.Equal(pair.Value.AsStringSlice(), want)
			}
		}
	}

	if !found {
		t.Errorf("no span has the tags %q", want)
	}
}

// With `failover: off`, a provider's 429 is the client's to handle: it gets
// the answer at once, as the provider wrote it, with no second try and no
// other upstream. The failure still counts toward taking the model out,
// and one of them is far from the five that do it.
func TestBusyWithoutFailover(t *testing.T) {
	t.Parallel()

	const busy = `{"type":"error","error":{"type":"rate_limit_error","message":"Slow down."}}`

	limited := func(ctx context.Context, call provider.Call) (*provider.Response, humane.Error) {
		response, problem := respond(429, "application/json", busy)(ctx, call)
		response.Header.Set("Retry-After", "7")

		return response, problem
	}

	fleet := newFleet(limited, respond(200, "application/json", answered), func(settings *config.Config) {
		upstream := settings.Upstreams["a"]
		upstream.Failover = "off"
		settings.Upstreams["a"] = upstream
		settings.Failover = config.Failover{Retries: config.FailureCounts{RateLimit: 3}, OpenAfter: config.FailureCounts{RateLimit: 5}}
	})

	// More refusals than it takes to pause an upstream with failover.
	const requests = 7

	for range requests {
		got := fleet.post(t.Context(), "/v1/messages", prompt("opus", ""))
		if got.Code != 429 || got.Body.String() != busy || got.Header().Get("Retry-After") != "7" {
			t.Fatalf("answer = %d %s with Retry-After %q, want the provider's own", got.Code, got.Body, got.Header().Get("Retry-After"))
		}
	}

	if a, b := len(fleet.a.Calls()), len(fleet.b.Calls()); a != requests || b != 0 {
		t.Errorf("a got %d calls and b %d, want one call for each request", a, b)
	}

	// Each failure is recorded for the health view, and none counts toward
	// a pause.
	failures := fleet.store.Failures()
	if len(failures) != requests {
		t.Fatalf("%d failures were recorded, want %d", len(failures), requests)
	}

	for _, failure := range failures {
		if failure.Kind != state.FailureRateLimit || failure.OpenAfter != 0 {
			t.Errorf("failure = %+v, want a rate limit that never opens the breaker", failure)
		}
	}
}

// The old system answered a provider's "this request is wrong" with a 429,
// or tried the same request again at every deployment. A 400 of a provider
// is the client's to read: same status, same body, one call, and no mark
// against the upstream.
func TestProvidersRefusalIsPassedOn(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name      string
		path      string
		body      string
		refusal   string
		wantCalls int
	}{
		{
			name: "a body the provider doesn't take", path: "/v1/messages", body: prompt("opus", ""), wantCalls: 1,
			refusal: `{"type":"error","error":{"type":"invalid_request_error","message":"max_tokens: 9000000 > 128000"}}`,
		},
		{
			// The gateway takes the encrypted items out once and asks
			// again. A provider that still says no has the last word.
			name: "encrypted reasoning that the provider can't read", path: "/v1/responses", wantCalls: 2,
			body:    `{"model":"gpt","input":[{"type":"reasoning","id":"rs_1","summary":[],"encrypted_content":"gAAAA-not-ours"},{"role":"user","content":"go on"}]}`,
			refusal: `{"error":{"code":"invalid_encrypted_content","type":"invalid_request_error","message":"The encrypted content could not be verified."}}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			fleet := newFleet(respond(400, "application/json", tc.refusal), respond(200, "application/json", answered), func(settings *config.Config) {
				settings.Failover.Retries = config.FailureCounts{RateLimit: 3, ServerError: 3}
			})

			got := fleet.post(t.Context(), tc.path, tc.body)
			if got.Code != 400 || got.Body.String() != tc.refusal {
				t.Errorf("answer = %d %s, want the provider's 400", got.Code, got.Body)
			}

			if got.Header().Get(protocol.ErrorHeader) != string(protocol.CodeUpstreamError) {
				t.Errorf("%s = %q", protocol.ErrorHeader, got.Header().Get(protocol.ErrorHeader))
			}

			if a, b := len(fleet.a.Calls()), len(fleet.b.Calls()); a != tc.wantCalls || b != 0 {
				t.Errorf("a got %d calls and b %d, want %d and none", a, b, tc.wantCalls)
			}

			if failures := fleet.store.Failures(); len(failures) != 0 {
				t.Errorf("the upstream was marked for the client's mistake: %+v", failures)
			}

			if settlements := fleet.store.Settlements(); len(settlements) != 1 || settlements[0].Event.Status != 400 || settlements[0].Event.Side != state.SideRequest {
				t.Errorf("settlements = %+v", settlements)
			}
		})
	}
}

// Cache markers for clients that set none are an option, off by default,
// for an upstream or for one model there. Only a request in the Messages
// format that goes out in that format gets them.
func TestCachePointsAreAnOption(t *testing.T) {
	t.Parallel()

	const marker = `"cache_control":{"type":"ephemeral"}`

	on, off := true, false

	cases := []struct {
		name     string
		upstream *bool
		model    *bool
		path     string
		body     string
		want     int
	}{
		{name: "off by default", path: "/v1/messages", body: prompt("opus", ""), want: 0},
		{name: "on for the upstream", upstream: &on, path: "/v1/messages", body: prompt("opus", `,"system":"Be brief."`), want: 2},
		{name: "on for the model", model: &on, path: "/v1/messages", body: prompt("opus", ""), want: 1},
		{name: "off for the model", upstream: &on, model: &off, path: "/v1/messages", body: prompt("opus", ""), want: 0},
		{name: "the client's own markers stay", upstream: &on, path: "/v1/messages", body: prompt("opus", `,"system":[{"type":"text","text":"Be brief.","cache_control":{"type":"ephemeral"}}]`), want: 1},
		{name: "another format has no markers", upstream: &on, path: "/v1/responses", body: ask("gpt", ""), want: 0},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			answer := respond(200, "application/json", answered)
			if tc.path == "/v1/responses" {
				answer = respond(200, "application/json", responded)
			}

			fleet := newFleet(answer, answer, func(settings *config.Config) {
				upstream := settings.Upstreams["a"]
				upstream.PromptCache.Inject = tc.upstream

				for index := range upstream.Models {
					upstream.Models[index].PromptCache.Inject = tc.model
				}

				settings.Upstreams["a"] = upstream
			})

			if got := fleet.post(t.Context(), tc.path, tc.body); got.Code != 200 {
				t.Fatalf("answer = %d %s", got.Code, got.Body)
			}

			sent := string(fleet.a.Calls()[0].Body)
			if got := strings.Count(sent, marker); got != tc.want {
				t.Errorf("%d markers, want %d in %s", got, tc.want, sent)
			}
		})
	}
}

// A client asks for Anthropic's betas in a header. Anthropic and Foundry
// read the header, Bedrock's runtime endpoint reads a list in the body, and
// a provider of another format knows none of them. The old system passed
// the header on to Bedrock, where it did nothing.
func TestBetasGoWhereTheUpstreamReadsThem(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name        string
		kind        config.UpstreamType
		betas       string
		header      []string
		more        string
		wantHeader  string
		wantBody    string
		wantDropped []string
		wantList    bool
	}{
		{
			name: "the header stays a header", header: []string{"context-1m-2025-08-07", "files-api-2025-04-14, interleaved-thinking-2025-05-14"},
			wantHeader: "context-1m-2025-08-07|files-api-2025-04-14, interleaved-thinking-2025-05-14",
		},
		{
			name: "Bedrock reads the body", kind: config.UpstreamBedrock, header: []string{"context-1m-2025-08-07, interleaved-thinking-2025-05-14", "context-1m-2025-08-07"},
			wantBody: `["context-1m-2025-08-07","interleaved-thinking-2025-05-14"]`,
		},
		{
			name: "what Bedrock doesn't have is left out", kind: config.UpstreamBedrock,
			header:   []string{"files-api-2025-04-14,context-1m-2025-08-07,mcp-client-2025-11-20,advisor-tool-2026-03-01,skills-2025-10-02,server-side-fallback-2026-07-01"},
			wantBody: `["context-1m-2025-08-07"]`,
			wantDropped: []string{
				"anthropic-beta.files-api-2025-04-14", "anthropic-beta.mcp-client-2025-11-20", "anthropic-beta.advisor-tool-2026-03-01",
				"anthropic-beta.skills-2025-10-02", "anthropic-beta.server-side-fallback-2026-07-01",
			},
		},
		{
			// Bedrock has no fallback and refuses its beta. The gateway asks
			// the models of the list itself, so neither goes there.
			name: "a request that uses the fallback sends Bedrock neither the list nor its beta", kind: config.UpstreamBedrock,
			header: []string{"server-side-fallback-2026-07-01"}, more: `,"fallbacks":[{"model":"opus"}]`,
			wantDropped: []string{"anthropic-beta.server-side-fallback-2026-07-01"},
		},
		{
			name: "Anthropic's own API runs the list itself", kind: config.UpstreamAnthropic, header: []string{"server-side-fallback-2026-07-01"},
			more: `,"fallbacks":[{"model":"opus"}]`, wantHeader: "server-side-fallback-2026-07-01", wantList: true,
		},
		{
			name: "a later date of a known beta is an unknown one", kind: config.UpstreamBedrock, header: []string{"mcp-client-2027-01-01"},
			wantBody: `["mcp-client-2027-01-01"]`,
		},
		{
			// No page names a beta for these features, so nothing is
			// guessed about a name that looks like one.
			name: "a beta nobody documents goes on", kind: config.UpstreamBedrock, header: []string{"web-search-2025-03-05,code-execution-2025-08-25"},
			wantBody: `["web-search-2025-03-05","code-execution-2025-08-25"]`,
		},
		{
			name: "a list in the body joins the header's", kind: config.UpstreamBedrock, header: []string{"context-1m-2025-08-07"},
			more:     `,"anthropic_beta":["effort-2025-11-24"],"betas":["tool-examples-2025-10-29","context-1m-2025-08-07"]`,
			wantBody: `["effort-2025-11-24","context-1m-2025-08-07","tool-examples-2025-10-29"]`,
		},
		{name: "no beta, no field", kind: config.UpstreamBedrock},
		{name: "a name that is no word is still JSON", kind: config.UpstreamBedrock, header: []string{`a"b\c`}, wantBody: `["a\"b\\c"]`},
		{
			name: "the SDK's parameter becomes the header", header: []string{"context-1m-2025-08-07"}, more: `,"betas":["effort-2025-11-24"]`,
			wantHeader: "context-1m-2025-08-07,effort-2025-11-24",
		},
		{name: "an upstream that is set to the header", kind: config.UpstreamBedrock, betas: config.BetasHeader, header: []string{"context-1m-2025-08-07"}, wantHeader: "context-1m-2025-08-07"},
		{name: "an upstream that is set to the body", betas: config.BetasBody, header: []string{"context-1m-2025-08-07"}, wantBody: `["context-1m-2025-08-07"]`},
		{
			name: "another format has no betas", kind: "translated", header: []string{"context-1m-2025-08-07"},
			wantDropped: []string{"header.anthropic-beta"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			answer := respond(200, "application/json", answered)
			if tc.kind == "translated" {
				answer = respond(200, "application/json", responded)
			}

			fleet := newFleet(answer, nil, func(settings *config.Config) {
				upstream := settings.Upstreams["a"]
				upstream.Betas = tc.betas

				if tc.kind == "translated" {
					upstream.Models[1].Formats = []string{"responses"}
				} else {
					upstream.Type = tc.kind
				}

				settings.Upstreams["a"] = upstream
			})

			request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/messages", strings.NewReader(prompt("opus", tc.more)))
			request.Header.Set("Authorization", "Bearer eva")

			for _, value := range tc.header {
				request.Header.Add("Anthropic-Beta", value)
			}

			recorder := httptest.NewRecorder()
			fleet.handler.ServeHTTP(recorder, request)

			if recorder.Code != 200 || len(fleet.a.Calls()) != 1 {
				t.Fatalf("answer = %d %s after %d calls", recorder.Code, recorder.Body, len(fleet.a.Calls()))
			}

			call := fleet.a.Calls()[0]
			if got := strings.Join(call.Header.Values("Anthropic-Beta"), "|"); got != tc.wantHeader {
				t.Errorf("header = %q, want %q", got, tc.wantHeader)
			}

			if got := gjson.GetBytes(call.Body, "anthropic_beta").Raw; got != tc.wantBody {
				t.Errorf("anthropic_beta = %s, want %s in %s", got, tc.wantBody, call.Body)
			}

			if gjson.GetBytes(call.Body, "fallbacks").Exists() != tc.wantList {
				t.Errorf("the list of fallback models: %s", call.Body)
			}

			if gjson.GetBytes(call.Body, "betas").Exists() || !gjson.ValidBytes(call.Body) {
				t.Errorf("the body is %s", call.Body)
			}

			// The body of a client that asks for no beta is the one it sent,
			// but for the model's name.
			if len(tc.header) == 0 && tc.more == "" && string(call.Body) != strings.Replace(prompt("opus", ""), `"opus"`, `"a-opus"`, 1) {
				t.Errorf("the body changed: %s", call.Body)
			}

			var dropped []string
			for _, name := range fleet.store.Settlements()[0].Event.Dropped {
				if strings.Contains(name, "anthropic-beta") {
					dropped = append(dropped, name)
				}
			}

			if !slices.Equal(dropped, tc.wantDropped) {
				t.Errorf("dropped = %q, want %q", dropped, tc.wantDropped)
			}
		})
	}
}

// The programs `aigw setup` connects don't all sign in the same way. Seen
// on the wire: Kilo and Pi send the token as an API key of Anthropic's API
// and nothing in `Authorization`, and Pi adds `?beta=true` to the path.
func TestHowProgramsCallTheMessagesAPI(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		path   string
		header map[string]string
		want   int
	}{
		{name: "OpenCode", path: "/v1/messages", header: map[string]string{"Authorization": "Bearer eva", "Anthropic-Version": "2023-06-01"}, want: 200},
		{name: "Kilo", path: "/v1/messages", header: map[string]string{"X-Api-Key": "eva", "Anthropic-Version": "2023-06-01"}, want: 200},
		{name: "Pi", path: "/v1/messages?beta=true", header: map[string]string{"X-Api-Key": "eva", "Anthropic-Version": "2023-06-01", "X-Session-Affinity": "s1"}, want: 200},
		{name: "nobody", path: "/v1/messages?beta=true", header: map[string]string{"Anthropic-Version": "2023-06-01"}, want: 401},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			fleet := newFleet(respond(200, "application/json", answered), nil, nil)

			request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, tc.path, strings.NewReader(prompt("opus", "")))
			for name, value := range tc.header {
				request.Header.Set(name, value)
			}

			recorder := httptest.NewRecorder()
			fleet.handler.ServeHTTP(recorder, request)

			if recorder.Code != tc.want {
				t.Fatalf("answer = %d %s, want %d", recorder.Code, recorder.Body, tc.want)
			}

			if tc.want != 200 {
				return
			}

			if session := fleet.store.Settlements()[0].Event.Session; (tc.name == "Pi") != (session == "s1") {
				t.Errorf("session = %q", session)
			}
		})
	}
}
