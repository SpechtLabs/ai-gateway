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
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/gateway/decide"
	"github.com/spechtlabs/ai-gateway/pkg/gateway/endpoint"
	"github.com/spechtlabs/ai-gateway/pkg/gateway/execute"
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

func newGateway(t *testing.T, answer func(ctx context.Context, call provider.Call) (*provider.Response, humane.Error), options ...endpoint.Option) *gateway {
	t.Helper()

	opus := priced("opus", "vendor/opus")
	opus.Limits = config.Limits{ContextWindow: 1_000_000, MaxOutput: 128_000}

	settings := &config.Config{
		Upstreams: map[string]config.Upstream{"main": {
			Models:     []config.UpstreamModel{opus, priced("fable", ""), priced("haiku", "")},
			DropParams: []config.DropRule{{Models: []string{"haiku"}, Params: []string{"temperature", "output_config.effort", "thinking.display"}}},
		}},
		Routes:       []config.Route{{Models: []string{"*"}, Upstreams: []string{"main"}}},
		DataPolicies: []config.DataPolicy{{Models: []string{"fable"}, Retention: "none"}},
		ModelGroups:  map[string][]string{"all": {"*"}, "fable": {"fable"}, "haiku": {"haiku"}},
		ModelAccess: config.ModelAccess{Default: []string{"all"}, Restricted: []string{"fable"}, Grants: []config.Grant{
			{Group: "engineering", Models: []string{"all", "fable"}}, {Group: "sales", Models: []string{"haiku"}},
		}},
		Aliases: map[string]string{"best": "fable"},
		Models: []config.Model{
			{Name: "fable"}, {Name: "opus", DisplayName: "Opus", Metadata: map[string]any{"setup": map[string]any{"priority": 5}}}, {Name: "haiku"},
		},
	}

	gateway := &gateway{store: &statemocks.Store{}, upstream: &providermocks.Provider{CallFunc: answer}, logs: &bytes.Buffer{}, spans: tracetest.NewInMemoryExporter()}
	gateway.gate = retention.NewGate(map[string]string{"main": "global"})

	logger := otelzap.New(zap.New(zapcore.NewCore(zapcore.NewJSONEncoder(zap.NewProductionEncoderConfig()), zapcore.AddSync(gateway.logs), zap.DebugLevel)))
	tracer := sdktrace.NewTracerProvider(sdktrace.WithSyncer(gateway.spans)).Tracer("test")

	gateway.verifier = &identitymocks.Verifier{Principals: map[string]identity.Principal{
		"engineer-" + tokenMarker: {ID: "test:eva", Groups: []string{"engineering"}},
		"seller-" + tokenMarker:   {ID: "test:sam", Groups: []string{"sales"}},
		"other-" + tokenMarker:    {ID: "test:ole"},
	}}
	providers := map[string]provider.Provider{"main": provider.NewGuarded("main", providerotel.New("main", gateway.upstream, tracer), gateway.gate)}
	executor := execute.New(stateotel.New(gateway.store, tracer), providers, "replica", execute.WithLogger(logger))

	mux := http.NewServeMux()
	endpoint.New(gateway.verifier, decide.New(settings, gateway.gate, nil), executor, logger, tracer, append(options, endpoint.WithBodyLimits(4096, 4096))...).Register(mux)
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
				answer = respond(200, "text/event-stream", started+delta+ended)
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
