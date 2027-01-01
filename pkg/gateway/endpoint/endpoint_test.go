package endpoint_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spechtlabs/go-otel-utils/otelzap"
	"go.opentelemetry.io/otel/attribute"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/clients/codex"
	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/gateway/decide"
	"github.com/spechtlabs/ai-gateway/pkg/gateway/endpoint"
	"github.com/spechtlabs/ai-gateway/pkg/gateway/execute"
	"github.com/spechtlabs/ai-gateway/pkg/guard/policy/policytest"
	"github.com/spechtlabs/ai-gateway/pkg/guard/retention"
	"github.com/spechtlabs/ai-gateway/pkg/guard/secret"
	"github.com/spechtlabs/ai-gateway/pkg/identity"
	identitymocks "github.com/spechtlabs/ai-gateway/pkg/identity/mocks"
	"github.com/spechtlabs/ai-gateway/pkg/provider"
	providermocks "github.com/spechtlabs/ai-gateway/pkg/provider/mocks"
	"github.com/spechtlabs/ai-gateway/pkg/provider/providerotel"
	"github.com/spechtlabs/ai-gateway/pkg/state"
	statemocks "github.com/spechtlabs/ai-gateway/pkg/state/mocks"
	"github.com/spechtlabs/ai-gateway/pkg/state/stateotel"
	"github.com/spechtlabs/ai-gateway/pkg/telemetry/content"
)

// The markers stand for everything that must never reach logs, traces or
// events.
const (
	promptMarker = "MARKER-PROMPT"
	answerMarker = "MARKER-ANSWER"
	tokenMarker  = "MARKER-TOKEN"
	secretMarker = "MARKER-UPSTREAM-ERROR"
)

// gateway is a handler with everything around it replaced.
type gateway struct {
	handler  http.Handler
	verifier *identitymocks.Verifier
	store    *statemocks.Store
	upstream *providermocks.Provider
	gate     *retention.Gate
	logs     *bytes.Buffer
	spans    *tracetest.InMemoryExporter
}

func priced(model, identifier string) config.UpstreamModel {
	one := 1.0

	return config.UpstreamModel{Model: model, ID: identifier, Price: config.Price{Rates: config.Rates{Input: &one, Output: &one, CacheRead: &one, CacheWrite: &one, CacheWrite1h: &one}}}
}

// The rules of the gateway of these tests: everybody but sellers has every
// model except `fable`, engineers have that one too, `best` stands for it,
// it must not be stored, and the small model takes fewer parameters.
const (
	gatewayAccess = `policy test.access: GatewayAccess@1

when "sales" not in user.groups {
  models(reason: everyone, names: ["*"], except: ["fable"])
}

when "engineering" in user.groups {
  models(reason: engineers, names: ["fable"])
}

when "sales" in user.groups {
  models(reason: sellers, names: ["haiku"])
}
`

	gatewayModels = `policy test.models: GatewayModel@1

match model.name {
  "best" => serve(reason: short_name, as: "fable")
  "fable" => route(reason: must_not_be_stored, via: [Step(upstream: "main")], retention: none)
  like "*" => route(reason: every_model, via: [Step(upstream: "main")])
}
`

	gatewayTranslation = policytest.AnyFormat + `
when model.name == "haiku" {
  drop(reason: the_model_rejects_it, params: ["temperature", "output_config.effort", "thinking.display"])
}
`
)

func newGateway(t *testing.T, answer func(ctx context.Context, call provider.Call) (*provider.Response, humane.Error), options ...endpoint.Option) *gateway {
	t.Helper()

	opus := priced("opus", "vendor/opus")
	opus.Limits = config.Limits{ContextWindow: 1_000_000, MaxOutput: 128_000}

	settings := &config.Config{
		Upstreams: map[string]config.Upstream{"main": {
			Models: []config.UpstreamModel{opus, priced("fable", ""), priced("haiku", "")},
		}},
		Models: []config.Model{
			{Name: "fable"},
			{Name: "opus", DisplayName: "Opus", Description: "For hard problems.", Metadata: map[string]any{"setup": map[string]any{"priority": 5}, "priority": 300, "codex": map[string]any{"responses_lite": true}}},
			{Name: "haiku", Metadata: map[string]any{"defaultFor": []any{"claude", "codex"}}},
		},
	}

	gateway := &gateway{store: &statemocks.Store{}, upstream: &providermocks.Provider{CallFunc: answer}, logs: &bytes.Buffer{}, spans: tracetest.NewInMemoryExporter()}
	gateway.gate = retention.NewGate(map[string]string{"main": "global"})

	logger := otelzap.New(zap.New(zapcore.NewCore(zapcore.NewJSONEncoder(zap.NewProductionEncoderConfig()), zapcore.Lock(zapcore.AddSync(gateway.logs)), zap.DebugLevel)))
	tracer := sdktrace.NewTracerProvider(sdktrace.WithSyncer(gateway.spans)).Tracer("test")

	gateway.verifier = &identitymocks.Verifier{Principals: map[string]identity.Principal{
		"engineer-" + tokenMarker: {ID: "test:eva", Groups: []string{"engineering"}},
		"seller-" + tokenMarker:   {ID: "test:sam", Groups: []string{"sales"}},
		"other-" + tokenMarker:    {ID: "test:ole"},
	}}
	providers := map[string]provider.Provider{"main": provider.NewGuarded("main", providerotel.New("main", gateway.upstream, tracer), gateway.gate)}
	executor := execute.New(stateotel.New(gateway.store, tracer), providers, "replica", execute.WithLogger(logger))

	mux := http.NewServeMux()
	endpoint.New(gateway.verifier, decide.New(settings, policytest.Engine(t, gatewayAccess, gatewayModels, gatewayTranslation), gateway.gate, nil), executor, logger, tracer, append(options, endpoint.WithBodyLimits(4096, 4096))...).Register(mux)
	gateway.handler = mux

	return gateway
}

func (gateway *gateway) prove(level retention.Level) {
	gateway.gate.Update([]retention.Proof{{Upstream: "main", Level: level, CheckedAt: time.Now()}})
}

func (gateway *gateway) post(t *testing.T, who, body string) *httptest.ResponseRecorder {
	t.Helper()

	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/messages", strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer "+who+"-"+tokenMarker)

	recorder := httptest.NewRecorder()
	gateway.handler.ServeHTTP(recorder, request)

	return recorder
}

func respond(status int, contentType, body string) func(context.Context, provider.Call) (*provider.Response, humane.Error) {
	return func(context.Context, provider.Call) (*provider.Response, humane.Error) {
		return &provider.Response{Status: status, Header: http.Header{"Content-Type": {contentType}}, Body: io.NopCloser(strings.NewReader(body))}, nil
	}
}

const (
	answered = `{"type":"message","content":[{"type":"text","text":"` + answerMarker + `"}],"usage":{"input_tokens":10,"output_tokens":5}}`
	started  = `data: {"type":"message_start","message":{"usage":{"input_tokens":10,"output_tokens":1}}}` + "\n\n"
	delta    = `data: {"type":"content_block_delta","delta":{"type":"text_delta","text":"` + answerMarker + `"}}` + "\n\n"
	ended    = `data: {"type":"message_delta","usage":{"output_tokens":5}}` + "\n\n" + `data: {"type":"message_stop"}` + "\n\n"

	// opened and closed are the events around a text, which a complete
	// stream has and the shortest one above leaves out.
	opened = `data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}` + "\n\n"
	closed = `data: {"type":"content_block_stop","index":0}` + "\n\n" + `data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":5}}` + "\n\n"
)

func prompt(model, more string) string {
	return fmt.Sprintf(`{"model":%q%s,"messages":[{"role":"user","content":"%s"}]}`, model, more, promptMarker)
}

func TestMessages(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name       string
		who        string
		body       string
		proof      retention.Level
		verdict    state.Verdict
		answer     func(context.Context, provider.Call) (*provider.Response, humane.Error)
		wantStatus int
		wantText   string
		wantCalls  int
		wantCost   int64
		wantKind   state.Kind
	}{
		{name: "answer", who: "other", body: prompt("opus", ""), wantStatus: 200, wantText: answerMarker, wantCalls: 1, wantCost: 15, wantKind: state.KindFinal},
		{name: "stream", who: "other", body: prompt("opus", `,"stream":true`), answer: respond(200, "text/event-stream", started+delta+ended), wantStatus: 200, wantText: "message_stop", wantCalls: 1, wantCost: 15, wantKind: state.KindFinal},
		{name: "stream breaks off", who: "other", body: prompt("opus", `,"stream":true`), answer: respond(200, "text/event-stream", started+delta), wantStatus: 200, wantCalls: 1, wantCost: 14, wantKind: state.KindPartial},
		{name: "answer without usage", who: "other", body: prompt("opus", ""), answer: respond(200, "application/json", `{}`), wantStatus: 200, wantCalls: 1, wantCost: 1018, wantKind: state.KindPartial},

		{name: "unknown caller", who: "nobody", body: prompt("opus", ""), wantStatus: 401},
		{name: "unknown model", who: "other", body: prompt("gpt", ""), wantStatus: 404, wantText: "You can use opus, haiku."},
		{name: "no access", who: "seller", body: prompt("opus", ""), wantStatus: 403, wantText: "You can use haiku."},
		{name: "no access to a fallback", who: "seller", body: prompt("haiku", `,"fallbacks":[{"model":"opus"}]`), wantStatus: 403},
		{name: "no access through an alias", who: "other", body: prompt("best", ""), proof: retention.LevelNone, wantStatus: 403},
		{name: "two models", who: "seller", body: `{"model":"haiku","model":"opus"}`, wantStatus: 400},
		{name: "too large", who: "other", body: prompt("opus", `,"x":"`+strings.Repeat("x", 5000)+`"`), wantStatus: 413},

		{name: "fable with proof", who: "engineer", body: prompt("fable", ""), proof: retention.LevelNone, wantStatus: 200, wantCalls: 1, wantCost: 15, wantKind: state.KindFinal},
		{name: "fable without proof", who: "engineer", body: prompt("fable", ""), wantStatus: 403, wantText: "fable"},
		{name: "fable with EFS", who: "engineer", body: prompt("fable", ""), proof: retention.LevelEFS, wantStatus: 403},
		{name: "fable by alias", who: "engineer", body: prompt("best", ""), wantStatus: 403},
		{name: "fable as fallback", who: "engineer", body: prompt("opus", `,"fallbacks":[{"model":"fable"}]`), wantStatus: 403, wantText: `"fable\" requires zero data retention`},
		{name: "fable as advisor", who: "engineer", body: prompt("opus", `,"tools":[{"type":"advisor_20260301","name":"advisor","model":"fable"}]`), wantStatus: 403},
		{name: "fable in an unknown field", who: "engineer", body: prompt("opus", `,"future":{"x":[{"model":"best"}]}`), wantStatus: 400, wantText: "future"},

		{name: "too many at once", who: "other", body: prompt("opus", ""), verdict: state.VerdictBusy, wantStatus: 429},
		{name: "empty redis", who: "other", body: prompt("opus", ""), verdict: state.VerdictRebuilding, wantStatus: 503},
		{name: "upstream login fails", who: "other", body: prompt("opus", ""), answer: respond(401, "application/json", secretMarker), wantStatus: 502, wantCalls: 1, wantKind: state.KindFinal},
		{name: "upstream is overloaded", who: "other", body: prompt("opus", ""), answer: respond(529, "application/json", `{"type":"error"}`), wantStatus: 529, wantCalls: 1, wantKind: state.KindFinal},
		{name: "upstream is down", who: "other", body: prompt("opus", ""), answer: func(context.Context, provider.Call) (*provider.Response, humane.Error) {
			return nil, humane.Wrap(errors.New("connection refused"), "It didn't answer.", "Check it.")
		}, wantStatus: 502, wantCalls: 1, wantKind: state.KindFinal},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			answer := tc.answer
			if answer == nil {
				answer = respond(200, "application/json", answered)
			}

			gateway := newGateway(t, answer)
			gateway.store.Answer.Verdict = tc.verdict

			if tc.proof != "" {
				gateway.prove(tc.proof)
			}

			got := gateway.post(t, tc.who, tc.body)
			if got.Code != tc.wantStatus || !strings.Contains(got.Body.String(), tc.wantText) {
				t.Errorf("answer = %d %s, want %d with %q", got.Code, got.Body, tc.wantStatus, tc.wantText)
			}

			if strings.Contains(got.Body.String(), secretMarker) {
				t.Error("the client sees the upstream's answer to our login")
			}

			if calls := gateway.upstream.Calls(); len(calls) != tc.wantCalls {
				t.Errorf("upstream got %d calls, want %d", len(calls), tc.wantCalls)
			}

			checkSettlement(t, gateway.store.Settlements(), tc.wantCalls, tc.wantCost, tc.wantKind)
			checkNoContent(t, gateway)
		})
	}
}

func checkSettlement(t *testing.T, settlements []state.Settlement, wantCount int, wantCost int64, wantKind state.Kind) {
	t.Helper()

	if len(settlements) != wantCount {
		t.Fatalf("%d settlements, want %d", len(settlements), wantCount)
	}

	for _, settlement := range settlements {
		if int64(settlement.Event.Cost) != wantCost || settlement.Event.Kind != wantKind {
			t.Errorf("charged %d (%s), want %d (%s)", settlement.Event.Cost, settlement.Event.Kind, wantCost, wantKind)
		}
	}
}

// checkNoContent searches everything the gateway writes down.
func checkNoContent(t *testing.T, gateway *gateway) {
	t.Helper()

	written, encodeErr := json.Marshal([]any{gateway.spans.GetSpans(), gateway.store.Starts(), gateway.store.Settlements(), gateway.logs.String()})
	if encodeErr != nil {
		t.Fatal(encodeErr)
	}

	for _, marker := range []string{promptMarker, answerMarker, tokenMarker, secretMarker} {
		if bytes.Contains(written, []byte(marker)) {
			t.Errorf("%s ended up in logs, traces or events:\n%s", marker, written)
		}
	}
}

// Even with full recording, a model with zero data retention leaves nothing
// in the trace.
func TestRecordedContent(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		mode   string
		body   string
		stream bool
		want   bool
	}{
		{name: "full", mode: config.ContentFull, body: prompt("opus", ""), want: true},
		{name: "redacted", mode: config.ContentRedacted, body: prompt("opus", ""), want: true},
		{name: "stream", mode: config.ContentFull, body: prompt("opus", `,"stream":true`), stream: true, want: true},
		{name: "none", mode: config.ContentNone, body: prompt("opus", "")},
		{name: "zero retention", mode: config.ContentFull, body: prompt("fable", "")},
		{name: "zero retention as fallback", mode: config.ContentFull, body: prompt("opus", `,"fallbacks":[{"model":"fable"}]`)},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			answer := respond(200, "application/json", answered)
			if tc.stream {
				answer = respond(200, "text/event-stream", started+opened+delta+closed+ended)
			}

			recorder := content.New(tc.mode, content.WithScanner(secret.New([]byte("key"))))
			gateway := newGateway(t, answer, endpoint.WithContent(recorder))
			gateway.prove(retention.LevelNone)

			if got := gateway.post(t, "engineer", tc.body); got.Code != http.StatusOK || !strings.Contains(got.Body.String(), answerMarker) {
				t.Fatalf("answer = %d %s", got.Code, got.Body)
			}

			spans, encodeErr := json.Marshal(gateway.spans.GetSpans())
			if encodeErr != nil {
				t.Fatal(encodeErr)
			}

			for _, marker := range []string{promptMarker, answerMarker} {
				if got := bytes.Contains(spans, []byte(marker)); got != tc.want {
					t.Errorf("%s in the trace: %t, want %t", marker, got, tc.want)
				}
			}

			// The same content in the structure of the GenAI conventions:
			// there with the raw bodies, and gone with them.
			written := map[attribute.Key]string{}

			for _, span := range gateway.spans.GetSpans() {
				for _, entry := range span.Attributes {
					written[entry.Key] = entry.Value.AsString()
				}
			}

			for key, marker := range map[attribute.Key]string{content.AttributeInputMessages: promptMarker, content.AttributeOutputMessages: answerMarker} {
				value, found := written[key]
				if found != tc.want || strings.Contains(value, marker) != tc.want || (found && !json.Valid([]byte(value))) {
					t.Errorf("%s = %q, want it with %s: %t", key, value, marker, tc.want)
				}
			}

			if _, found := written[content.AttributeFinishReasons]; found != tc.want {
				t.Errorf("the trace says why the model stopped: %t, want %t", found, tc.want)
			}

			if strings.Contains(gateway.logs.String(), "MARKER") {
				t.Errorf("content in the log: %s", gateway.logs)
			}
		})
	}
}

// The provider gets its own name for the model, and the body otherwise as
// the client sent it.
func TestForwardedBody(t *testing.T) {
	t.Parallel()

	gateway := newGateway(t, respond(200, "application/json", answered))
	gateway.post(t, "other", prompt("opus", `,  "temperature":1.0`))

	if got, want := string(gateway.upstream.Calls()[0].Body), prompt("vendor/opus", `,  "temperature":1.0`); got != want {
		t.Errorf("body = %s, want %s", got, want)
	}
}

// A client that gets a 401 asks the person to sign in again, which doesn't
// help while the issuer is down.
func TestIssuerUnreachable(t *testing.T) {
	t.Parallel()

	gateway := newGateway(t, nil)
	gateway.verifier.Problem = humane.Wrap(identity.ErrIssuerUnreachable, "The sign-in service can't be reached.", "Try again.")

	if got := gateway.post(t, "other", prompt("opus", "")); got.Code != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want 503", got.Code)
	}
}

func TestModels(t *testing.T) {
	t.Parallel()

	gateway := newGateway(t, nil)

	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/models", http.NoBody)
	request.Header.Set("X-Api-Key", "other-"+tokenMarker)

	recorder := httptest.NewRecorder()
	gateway.handler.ServeHTTP(recorder, request)

	if body := recorder.Body.String(); strings.Contains(body, "fable") || !strings.Contains(body, "opus") {
		t.Errorf("models = %s, want opus without fable", body)
	}
}

func TestModelsForClaudeCode(t *testing.T) {
	t.Parallel()

	gateway := newGateway(t, nil)

	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/models?limit=1000", http.NoBody)
	request.Header.Set("X-Api-Key", "other-"+tokenMarker)
	request.Header.Set("Authorization", "Bearer other-"+tokenMarker)

	recorder := httptest.NewRecorder()
	gateway.handler.ServeHTTP(recorder, request)

	// Claude Code reads `id`, `display_name` and `description`.
	want := `{"type":"model","id":"opus","display_name":"Opus","description":"For hard problems.","created_at":"2026-01-01T00:00:00Z","max_input_tokens":1000000,"max_tokens":128000}`
	if body := recorder.Body.String(); !strings.Contains(body, want) || strings.Contains(body, "fable") {
		t.Errorf("models = %s, want %s", body, want)
	}
}

func TestCodexCatalog(t *testing.T) {
	t.Parallel()

	catalog, catalogErr := codex.New(nil)
	if catalogErr != nil {
		t.Fatal(catalogErr.Display())
	}

	gateway := newGateway(t, nil, endpoint.WithCodexCatalog(catalog))

	ask := func(token, tag string) *httptest.ResponseRecorder {
		request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/models?client_version=0.179.0", http.NoBody)
		request.Header.Set("Authorization", "Bearer "+token)
		request.Header.Set("If-None-Match", tag)

		recorder := httptest.NewRecorder()
		gateway.handler.ServeHTTP(recorder, request)

		return recorder
	}

	first := ask("other-"+tokenMarker, "")

	var list struct {
		Models []struct {
			Slug          string `json:"slug"`
			DisplayName   string `json:"display_name"`
			Priority      int    `json:"priority"`
			ContextWindow int64  `json:"context_window"`
			Lite          bool   `json:"use_responses_lite"`
		} `json:"models"`
	}

	if decodeErr := json.Unmarshal(first.Body.Bytes(), &list); decodeErr != nil {
		t.Fatal(decodeErr)
	}

	// haiku is the default for Codex, and opus is preferred over nothing.
	if len(list.Models) != 2 || list.Models[0].Slug != "haiku" || list.Models[1].Slug != "opus" || list.Models[1].Priority != 1 {
		t.Fatalf("models = %+v", list.Models)
	}

	if opus := list.Models[1]; opus.DisplayName != "Opus" || opus.ContextWindow != 1_000_000 || !opus.Lite {
		t.Errorf("opus = %+v", opus)
	}

	tag := first.Header().Get("ETag")
	if again := ask("other-"+tokenMarker, tag); tag == "" || again.Code != http.StatusNotModified || again.Body.Len() != 0 {
		t.Errorf("the same list again = %d with %d bytes, tag %q", again.Code, again.Body.Len(), tag)
	}

	// Someone with other models has another list, so the tag differs.
	if other := ask("seller-"+tokenMarker, tag); other.Code != http.StatusOK || strings.Contains(other.Body.String(), `"slug":"opus"`) {
		t.Errorf("the seller's list = %d %s", other.Code, other.Body.String()[:min(200, other.Body.Len())])
	}

	if unsigned := ask("nobody", ""); unsigned.Code != http.StatusUnauthorized {
		t.Errorf("without a sign-in = %d", unsigned.Code)
	}
}

func TestDiscovery(t *testing.T) {
	t.Parallel()

	document := v1alpha1.Discovery{
		Gateway: "https://ai.example.com", Formats: []string{"messages"}, Version: "1.2.3",
		SignIn: &v1alpha1.DiscoverySignIn{Issuer: "https://login.example.com", ClientID: "cli", Scopes: []string{"openid"}, Token: "access"},
	}

	get := func(gateway *gateway) *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		gateway.handler.ServeHTTP(recorder, httptest.NewRequestWithContext(t.Context(), http.MethodGet, endpoint.DiscoveryPath, http.NoBody))

		return recorder
	}

	// It answers without a sign-in, because programs read it to sign in. So
	// it holds what that takes and nothing else: no version, no formats.
	want := `{"gateway":"https://ai.example.com","signIn":{"issuer":"https://login.example.com","clientId":"cli","scopes":["openid"],"token":"access"}}`
	if answer := get(newGateway(t, nil, endpoint.WithDiscovery(document))); answer.Code != http.StatusOK || strings.TrimSpace(answer.Body.String()) != want {
		t.Errorf("discovery = %d %s", answer.Code, answer.Body.String())
	}

	if answer := get(newGateway(t, nil)); answer.Code != http.StatusNotFound {
		t.Errorf("without a document = %d", answer.Code)
	}
}

func TestModelsForCodex(t *testing.T) {
	t.Parallel()

	gateway := newGateway(t, nil)

	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/models?client_version=0.178.0", http.NoBody)
	request.Header.Set("Authorization", "Bearer other-"+tokenMarker)

	recorder := httptest.NewRecorder()
	gateway.handler.ServeHTTP(recorder, request)

	// Codex logs an error at every start if this list is missing.
	if body := recorder.Body.String(); !strings.Contains(body, `"models":[]`) || !strings.Contains(body, `"object":"list"`) {
		t.Errorf("models = %s, want both lists", body)
	}
}

// Which models exist is for people who signed in. Nothing a stranger can ask
// may name one, whatever shape of list they ask for.
func TestStrangersLearnNoModels(t *testing.T) {
	t.Parallel()

	document := v1alpha1.Discovery{Gateway: "https://ai.example.com", Formats: []string{"messages"}, Version: "1.2.3"}
	gateway := newGateway(t, nil, endpoint.WithDiscovery(document))

	for _, path := range []string{"/v1/models", "/v1/models?limit=1000", "/v1/models?client_version=0.179.0", "/v1/models/opus", endpoint.DiscoveryPath} {
		for _, header := range []string{"", "Authorization", "x-api-key"} {
			request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, http.NoBody)
			if header != "" {
				request.Header.Set(header, "Bearer made-up")
			}

			recorder := httptest.NewRecorder()
			gateway.handler.ServeHTTP(recorder, request)

			body := recorder.Body.String()
			if path != endpoint.DiscoveryPath && recorder.Code != http.StatusUnauthorized && recorder.Code != http.StatusNotFound {
				t.Errorf("%s with %q = %d, want a refusal", path, header, recorder.Code)
			}

			for _, private := range []string{"opus", "haiku", "claude", "1.2.3", "formats"} {
				if strings.Contains(body, private) {
					t.Errorf("%s with %q names %q: %s", path, header, private, body)
				}
			}
		}
	}
}
