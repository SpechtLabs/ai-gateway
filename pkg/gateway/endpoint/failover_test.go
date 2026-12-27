package endpoint_test

import (
	"context"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spechtlabs/go-otel-utils/otelzap"
	"github.com/tidwall/gjson"
	"go.opentelemetry.io/otel/trace/noop"
	"go.uber.org/zap"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/envelope/convert"
	"github.com/spechtlabs/ai-gateway/pkg/envelope/keyring"
	"github.com/spechtlabs/ai-gateway/pkg/envelope/seal"
	"github.com/spechtlabs/ai-gateway/pkg/gateway/decide"
	"github.com/spechtlabs/ai-gateway/pkg/gateway/endpoint"
	"github.com/spechtlabs/ai-gateway/pkg/gateway/execute"
	"github.com/spechtlabs/ai-gateway/pkg/gateway/refused"
	"github.com/spechtlabs/ai-gateway/pkg/guard/policy"
	"github.com/spechtlabs/ai-gateway/pkg/guard/policy/policytest"
	"github.com/spechtlabs/ai-gateway/pkg/guard/retention"
	"github.com/spechtlabs/ai-gateway/pkg/identity"
	identitymocks "github.com/spechtlabs/ai-gateway/pkg/identity/mocks"
	"github.com/spechtlabs/ai-gateway/pkg/metering/budget"
	"github.com/spechtlabs/ai-gateway/pkg/metering/cost"
	"github.com/spechtlabs/ai-gateway/pkg/provider"
	providermocks "github.com/spechtlabs/ai-gateway/pkg/provider/mocks"
	"github.com/spechtlabs/ai-gateway/pkg/state"
	statemocks "github.com/spechtlabs/ai-gateway/pkg/state/mocks"
)

type answerFunc = func(ctx context.Context, call provider.Call) (*provider.Response, humane.Error)

// fleet is a gateway with two upstreams, `a` first. Both serve `gpt` with
// Responses and `opus` with Messages; only `a` is in another provider's
// hands, so neither can read what the other encrypted.
type fleet struct {
	handler http.Handler
	store   *statemocks.Store
	a, b    *providermocks.Provider

	// refusals counts what was refused before it started, and counted is
	// where a flush sends it.
	refusals *refused.Tally
	counted  *statemocks.Jobs

	// verifier knows the people. `eva` is in no group.
	verifier *identitymocks.Verifier

	// rules are the policies. A test replaces them to change a rule while
	// the gateway runs.
	rules *policy.Engine
}

// sessions remembers the model a name stood for in a session, as the
// shared state does.
type sessions struct {
	mutex  sync.Mutex
	models map[string]string
}

// SessionModel implements endpoint.SessionModels.
func (sessions *sessions) SessionModel(_ context.Context, session, name, proposed string) (string, humane.Error) {
	sessions.mutex.Lock()
	defer sessions.mutex.Unlock()

	if session == "" {
		return proposed, nil
	}

	if kept, known := sessions.models[session+" "+name]; known {
		return kept, nil
	}

	sessions.models[session+" "+name] = proposed

	return proposed, nil
}

func principalOf(id string, groups ...string) identity.Principal {
	return identity.Principal{ID: id, Groups: groups}
}

// newFleet builds a gateway where everybody may use every model, every
// model takes the upstreams in the order of their names, and every format
// may be translated.
func newFleet(a, b answerFunc, change func(settings *config.Config), options ...execute.Option) *fleet {
	return newRuledFleet(a, b, change, nil, options...)
}

// newRuledFleet is newFleet with policies of the test's own. A kind the
// sources leave out has the rules of newFleet.
func newRuledFleet(a, b answerFunc, change func(settings *config.Config), sources []string, options ...execute.Option) *fleet {
	entries := func(name string) []config.UpstreamModel {
		gpt := priced("gpt", name+"-gpt")
		gpt.Formats = []string{"responses", "chat"}

		return []config.UpstreamModel{gpt, priced("opus", name+"-opus")}
	}
	settings := &config.Config{
		Upstreams:   map[string]config.Upstream{"a": {Models: entries("a")}, "b": {Models: entries("b")}},
		ModelGroups: map[string][]string{"all": {"*"}},
		Budgets:     []config.Budget{{Name: "weekly", Window: config.Window{Type: config.WindowFixed, Every: "week", Start: "monday", Timezone: "UTC"}, Default: &config.Limit{Dollars: 40}}},
		Models:      []config.Model{{Name: "gpt"}, {Name: "opus"}},
		Failover:    config.Failover{Retries: config.FailureCounts{RateLimit: 1}, OpenAfter: config.FailureCounts{ServerError: 3}},
	}
	if change != nil {
		change(settings)
	}

	fleet := &fleet{store: &statemocks.Store{}, a: &providermocks.Provider{CallFunc: a}, b: &providermocks.Provider{CallFunc: b}}
	fleet.counted = &statemocks.Jobs{}
	fleet.refusals = refused.New(fleet.counted, "replica")
	gate := retention.NewGate(nil)
	tracer := noop.NewTracerProvider().Tracer("test")
	logger := otelzap.New(zap.NewNop())

	converter := convert.New(seal.New(keyring.New("k1", []keyring.Key{{ID: "k1", Secret: []byte(strings.Repeat("k", keyring.KeySize))}})))
	executor := execute.New(fleet.store, map[string]provider.Provider{"a": provider.NewGuarded("a", fleet.a, gate), "b": provider.NewGuarded("b", fleet.b, gate)}, "replica",
		append([]execute.Option{execute.WithRefusals(fleet.refusals), execute.WithSealing(converter, false), execute.WithFailover(settings.Failover), execute.WithBudgets(budget.New(settings.Budgets, settings.ModelGroups))}, options...)...)

	mux := http.NewServeMux()
	fleet.verifier = &identitymocks.Verifier{Principals: map[string]identity.Principal{"eva": {ID: "test:eva"}}}
	fleet.rules = rulesOf(settings, sources)
	endpoint.New(fleet.verifier, decide.New(settings, fleet.rules, gate, nil), executor, logger, tracer,
		endpoint.WithRefusals(fleet.refusals), endpoint.WithSessionModels(&sessions{models: map[string]string{}})).Register(mux)
	fleet.handler = mux

	return fleet
}

func (fleet *fleet) post(ctx context.Context, path, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequestWithContext(ctx, http.MethodPost, path, strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer eva")

	recorder := httptest.NewRecorder()
	fleet.handler.ServeHTTP(recorder, request)

	return recorder
}

const responded = `{"id":"resp_1","object":"response","status":"completed","output":[` +
	`{"type":"reasoning","id":"rs_1","summary":[{"type":"summary_text","text":"thought"}],"encrypted_content":"SECRET-OF-A"},` +
	`{"type":"message","role":"assistant","content":[{"type":"output_text","text":"done"}]}],"usage":{"input_tokens":10,"output_tokens":5}}`

func ask(model string, more string) string {
	return `{"model":"` + model + `","input":"hello"` + more + `}`
}

func TestFailover(t *testing.T) {
	t.Parallel()

	good := respond(200, "application/json", answered)
	goodStream := respond(200, "text/event-stream", started+delta+ended)
	overloaded := respond(200, "text/event-stream", "event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"overloaded_error\"}}\n\n")
	dead := func(context.Context, provider.Call) (*provider.Response, humane.Error) {
		return nil, humane.Wrap(errors.New("connection refused"), "It didn't answer.", "Check it.")
	}
	silent := func(context.Context, provider.Call) (*provider.Response, humane.Error) {
		return nil, humane.Wrap(context.Canceled, "It didn't answer.", "Check it.")
	}

	cases := []struct {
		name         string
		a, b         answerFunc
		stream       bool
		off          bool
		wantStatus   int
		wantA, wantB int
		wantFailures []state.FailureKind
	}{
		{name: "both fine", a: good, b: good, wantStatus: 200, wantA: 1},
		{name: "server error", a: respond(500, "application/json", `{}`), b: good, wantStatus: 200, wantA: 1, wantB: 1, wantFailures: []state.FailureKind{state.FailureServer}},
		{name: "unreachable", a: dead, b: good, wantStatus: 200, wantA: 1, wantB: 1, wantFailures: []state.FailureKind{state.FailureServer}},
		{name: "too slow", a: silent, b: good, wantStatus: 200, wantA: 1, wantB: 1, wantFailures: []state.FailureKind{state.FailureTimeout}},
		{name: "rate limit is tried again first", a: respond(429, "application/json", `{}`), b: good, wantStatus: 200, wantA: 2, wantB: 1, wantFailures: []state.FailureKind{state.FailureRateLimit, state.FailureRateLimit}},
		{name: "our login fails", a: respond(403, "application/json", `{}`), b: good, wantStatus: 200, wantA: 1, wantB: 1, wantFailures: []state.FailureKind{state.FailureAuth}},
		{name: "stream starts with an error", a: overloaded, b: goodStream, stream: true, wantStatus: 200, wantA: 1, wantB: 1, wantFailures: []state.FailureKind{state.FailureServer}},
		{name: "the client's mistake", a: respond(400, "application/json", `{"error":{"message":"max_tokens"}}`), b: good, wantStatus: 400, wantA: 1},
		{name: "all fail", a: dead, b: dead, wantStatus: 502, wantA: 1, wantB: 1, wantFailures: []state.FailureKind{state.FailureServer, state.FailureServer}},
		{name: "failover is off", a: respond(503, "application/json", `{}`), b: good, off: true, wantStatus: 503, wantA: 1, wantFailures: []state.FailureKind{state.FailureServer}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			fleet := newFleet(tc.a, tc.b, func(settings *config.Config) {
				if tc.off {
					upstream := settings.Upstreams["a"]
					upstream.Failover = "off"
					settings.Upstreams["a"] = upstream
				}
			})

			more := ""
			if tc.stream {
				more = `,"stream":true`
			}

			got := fleet.post(t.Context(), "/v1/messages", prompt("opus", more))
			if got.Code != tc.wantStatus {
				t.Errorf("status = %d %s, want %d", got.Code, got.Body, tc.wantStatus)
			}

			if a, b := len(fleet.a.Calls()), len(fleet.b.Calls()); a != tc.wantA || b != tc.wantB {
				t.Errorf("a got %d calls and b %d, want %d and %d", a, b, tc.wantA, tc.wantB)
			}

			var kinds []state.FailureKind
			for _, failure := range fleet.store.Failures() {
				kinds = append(kinds, failure.Kind)
			}

			if len(kinds) != len(tc.wantFailures) {
				t.Fatalf("failures = %v, want %v", kinds, tc.wantFailures)
			}

			for index := range kinds {
				if kinds[index] != tc.wantFailures[index] {
					t.Errorf("failures = %v, want %v", kinds, tc.wantFailures)
				}
			}

			if settlements := fleet.store.Settlements(); len(settlements) != 1 || settlements[0].Event.Attempts != tc.wantA+tc.wantB {
				t.Errorf("settlements = %+v", settlements)
			}
		})
	}
}

// The reason this gateway exists: a session with encrypted reasoning moves
// to another provider.
func TestEncryptedReasoningMoves(t *testing.T) {
	t.Parallel()

	down := &atomic.Bool{}
	fleet := newFleet(func(ctx context.Context, call provider.Call) (*provider.Response, humane.Error) {
		if down.Load() {
			return respond(503, "application/json", `{}`)(ctx, call)
		}

		return respond(200, "application/json", responded)(ctx, call)
	}, respond(200, "application/json", strings.ReplaceAll(responded, "SECRET-OF-A", "SECRET-OF-B")), nil)

	first := fleet.post(t.Context(), "/v1/responses", ask("gpt", `,"include":["reasoning.encrypted_content"]`))
	if first.Code != 200 || strings.Contains(first.Body.String(), "SECRET-OF-A") {
		t.Fatalf("the first answer isn't sealed: %d %s", first.Code, first.Body)
	}

	reasoning, message := gjson.Get(first.Body.String(), "output.0").Raw, gjson.Get(first.Body.String(), "output.1").Raw
	next := `{"model":"gpt","input":[{"role":"user","content":"hello"},` + reasoning + `,` + message + `,{"role":"user","content":"go on"}]}`

	// The same upstream gets its own content back.
	if got := fleet.post(t.Context(), "/v1/responses", next); got.Code != 200 || !strings.Contains(string(fleet.a.Calls()[1].Body), "SECRET-OF-A") {
		t.Fatalf("a didn't get its reasoning back: %d %s", got.Code, fleet.a.Calls()[1].Body)
	}

	if origins := fleet.store.Starts()[1].Origins; len(origins) != 1 || origins[0] != "a" {
		t.Errorf("origins = %v, want a", origins)
	}

	down.Store(true)

	if got := fleet.post(t.Context(), "/v1/responses", next); got.Code != 200 {
		t.Fatalf("the session is stuck: %d %s", got.Code, got.Body)
	}

	received := string(fleet.b.Calls()[0].Body)
	if strings.Contains(received, "SECRET-OF-A") || strings.Contains(received, seal.Prefix) {
		t.Errorf("b got content it can't read: %s", received)
	}

	if !strings.Contains(received, "go on") || gjson.Get(received, "store").Raw != "false" || gjson.Get(received, "model").String() != "b-gpt" {
		t.Errorf("b got a wrong request: %s", received)
	}
}

// If an upstream refuses its own content, for example after it changed its
// keys, the request is converted once and tried again.
func TestRefusedReasoning(t *testing.T) {
	t.Parallel()

	fleet := newFleet(func(ctx context.Context, call provider.Call) (*provider.Response, humane.Error) {
		if strings.Contains(string(call.Body), "SECRET-OF-A") {
			return respond(400, "application/json", `{"error":{"code":"invalid_encrypted_content","message":"The encrypted content could not be verified."}}`)(ctx, call)
		}

		return respond(200, "application/json", responded)(ctx, call)
	}, nil, nil)

	first := fleet.post(t.Context(), "/v1/responses", ask("gpt", "")).Body.String()

	got := fleet.post(t.Context(), "/v1/responses", `{"model":"gpt","input":[`+gjson.Get(first, "output.0").Raw+`,{"role":"user","content":"go on"}]}`)
	if got.Code != 200 || len(fleet.a.Calls()) != 3 || len(fleet.store.Failures()) != 0 {
		t.Errorf("answer = %d %s after %d calls", got.Code, got.Body, len(fleet.a.Calls()))
	}
}

// A compacted conversation is readable only for its provider, so the
// gateway asks for a summary in plain text as well, and charges it.
func TestCompactionMoves(t *testing.T) {
	t.Parallel()

	down := &atomic.Bool{}
	fleet := newFleet(func(ctx context.Context, call provider.Call) (*provider.Response, humane.Error) {
		switch {
		case down.Load():
			return respond(503, "application/json", `{}`)(ctx, call)
		case call.Operation == "compact":
			return respond(200, "application/json", `{"object":"response.compaction","output":[{"type":"compaction","id":"cmp_1","encrypted_content":"COMPACTED-BY-A"}],"usage":{"input_tokens":100,"output_tokens":20}}`)(ctx, call)
		default:
			return respond(200, "application/json", `{"output":[{"type":"message","content":[{"type":"output_text","text":"SUMMARY-TEXT"}]}],"usage":{"input_tokens":50,"output_tokens":30}}`)(ctx, call)
		}
	}, respond(200, "application/json", responded), nil)

	compacted := fleet.post(t.Context(), "/v1/responses/compact", `{"model":"gpt","input":[{"role":"user","content":"a long story"}]}`)
	if compacted.Code != 200 || strings.Contains(compacted.Body.String(), "COMPACTED-BY-A") || strings.Contains(compacted.Body.String(), "SUMMARY-TEXT") {
		t.Fatalf("compaction = %d %s", compacted.Code, compacted.Body)
	}

	if charged := fleet.store.Settlements()[0].Event; int64(charged.Cost) != 200 {
		t.Errorf("charged %d, want 200 with the summary", charged.Cost)
	}

	down.Store(true)

	got := fleet.post(t.Context(), "/v1/responses", `{"model":"gpt","input":[`+gjson.Get(compacted.Body.String(), "output.0").Raw+`,{"role":"user","content":"go on"}]}`)
	if got.Code != 200 {
		t.Fatalf("the session is stuck: %d %s", got.Code, got.Body)
	}

	if received := string(fleet.b.Calls()[0].Body); !strings.Contains(received, "SUMMARY-TEXT") || strings.Contains(received, "COMPACTED-BY-A") {
		t.Errorf("b didn't get the summary: %s", received)
	}
}

func TestBudgetUsedUp(t *testing.T) {
	t.Parallel()

	fleet := newFleet(nil, nil, nil)
	ends := time.Now().Add(50 * time.Hour)
	fleet.store.Answer = state.Started{Verdict: state.VerdictBudget, Budgets: []state.BudgetState{{Name: "weekly", Limit: 40_000_000, Spent: 40_100_000, End: ends.Unix()}}}

	got := fleet.post(t.Context(), "/v1/messages", prompt("opus", ""))
	if got.Code != 429 || !strings.Contains(got.Body.String(), "$40.10 of $40.00") || !strings.Contains(got.Body.String(), "2 days") {
		t.Errorf("answer = %d %s", got.Code, got.Body)
	}

	// Clients must not try again by themselves until Monday.
	if got.Header().Get("X-Should-Retry") != "false" || !strings.Contains(got.Header().Get("X-Aigw-Budget"), "weekly; remaining=0.00; limit=40.00") {
		t.Errorf("headers = %v", got.Header())
	}

	if start := fleet.store.Starts()[0]; len(start.Budgets) != 1 || start.Budgets[0].Limit != cost.Micros(40_000_000) {
		t.Errorf("budgets = %+v", start.Budgets)
	}
}

// The refusal names the reset in the budget's own timezone, and amounts
// below a cent with enough digits to tell them apart.
func TestBudgetUsedUpInItsTimezone(t *testing.T) {
	t.Parallel()

	fleet := newFleet(nil, nil, func(settings *config.Config) { settings.Budgets[0].Window.Timezone = "Europe/Berlin" })

	// Midnight on Monday in Berlin, which is still Sunday in UTC.
	ends := time.Date(2030, time.January, 6, 23, 0, 0, 0, time.UTC)
	fleet.store.Answer = state.Started{Verdict: state.VerdictBudget, Budgets: []state.BudgetState{{Name: "weekly", Limit: 4_000, Spent: 8_000, End: ends.Unix()}}}

	got := fleet.post(t.Context(), "/v1/responses", `{"model":"gpt","input":"Hi."}`)
	for _, want := range []string{"$0.0080 of $0.0040", "on Monday at 00:00 CET"} {
		if !strings.Contains(got.Body.String(), want) {
			t.Errorf("the answer lacks %q: %s", want, got.Body)
		}
	}
}

// After the client left, the gateway reads on for a while to learn the real
// usage, and otherwise estimates what it didn't see.
func TestClientLeaves(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		finishes bool
		wantCost int64
		wantKind state.Kind
	}{
		{name: "the rest arrives", finishes: true, wantCost: 15, wantKind: state.KindFinal},
		{name: "it takes too long", wantCost: 10 + 4 + 1000, wantKind: state.KindPartial},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			client, leave := context.WithCancel(t.Context())
			defer leave()

			fleet := newFleet(func(ctx context.Context, _ provider.Call) (*provider.Response, humane.Error) {
				reader, writer := io.Pipe()

				go func() {
					_, _ = writer.Write([]byte(started + delta))

					leave()

					if tc.finishes {
						_, _ = writer.Write([]byte(ended))
						_ = writer.Close()

						return
					}

					<-ctx.Done()
					_ = writer.CloseWithError(ctx.Err())
				}()

				return &provider.Response{Status: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: reader}, nil
			}, nil, nil, execute.WithLinger(100*time.Millisecond))

			fleet.post(client, "/v1/messages", prompt("opus", `,"stream":true`))

			if charged := fleet.store.Settlements()[0].Event; int64(charged.Cost) != tc.wantCost || charged.Kind != tc.wantKind {
				t.Errorf("charged %d (%s), want %d (%s)", charged.Cost, charged.Kind, tc.wantCost, tc.wantKind)
			}
		})
	}
}

// Codex can use Claude: the request and the answer are translated.
func TestTranslated(t *testing.T) {
	t.Parallel()

	fleet := newFleet(respond(200, "application/json", `{"id":"msg_1","type":"message","role":"assistant","model":"x","content":[{"type":"text","text":"hi"}],"stop_reason":"end_turn","usage":{"input_tokens":10,"output_tokens":5}}`), nil, nil)

	got := fleet.post(t.Context(), "/v1/responses", ask("opus", ""))
	if got.Code != 200 || gjson.Get(got.Body.String(), "output.0.content.0.text").String() != "hi" || gjson.Get(got.Body.String(), "model").String() != "opus" {
		t.Errorf("answer = %d %s", got.Code, got.Body)
	}

	if sent := string(fleet.a.Calls()[0].Body); !gjson.Get(sent, "messages.0").Exists() || gjson.Get(sent, "model").String() != "a-opus" {
		t.Errorf("a got %s", sent)
	}

	if charged := fleet.store.Settlements()[0].Event.Cost; charged != 15 {
		t.Errorf("charged %d, want 15", charged)
	}
}

// Chat clients that don't ask for the usage must not see it, but the
// gateway needs it.
func TestChatUsage(t *testing.T) {
	t.Parallel()

	stream := `data: {"object":"chat.completion.chunk","choices":[{"index":0,"delta":{"content":"hi"}}],"usage":null}` + "\n\n" +
		`data: {"object":"chat.completion.chunk","choices":[],"usage":{"prompt_tokens":10,"completion_tokens":5}}` + "\n\n" + "data: [DONE]\n\n"
	fleet := newFleet(respond(200, "text/event-stream", stream), nil, nil)

	got := fleet.post(t.Context(), "/v1/chat/completions", `{"model":"gpt","stream":true,"messages":[{"role":"user","content":"hello"}]}`)
	if strings.Contains(got.Body.String(), "prompt_tokens") || !strings.Contains(got.Body.String(), "[DONE]") {
		t.Errorf("answer = %s", got.Body)
	}

	if !gjson.GetBytes(fleet.a.Calls()[0].Body, "stream_options.include_usage").Bool() || fleet.store.Settlements()[0].Event.Cost != 15 {
		t.Errorf("sent %s, charged %d", fleet.a.Calls()[0].Body, fleet.store.Settlements()[0].Event.Cost)
	}
}

// rulesOf compiles the sources, with the rules of newFleet for every kind
// they leave out.
func rulesOf(settings *config.Config, sources []string) *policy.Engine {
	defaults := map[string]string{
		"GatewayAccess@1":      policytest.Everyone,
		"GatewayModel@1":       policytest.Route(slices.Sorted(maps.Keys(settings.Upstreams))...),
		"GatewayTranslation@1": policytest.AnyFormat,
	}

	all := slices.Clone(sources)

	for _, kind := range slices.Sorted(maps.Keys(defaults)) {
		if !slices.ContainsFunc(sources, func(source string) bool { return strings.Contains(source, kind) }) {
			all = append(all, defaults[kind])
		}
	}

	engine, compileErr := policytest.Compiled(all...)
	if compileErr != nil {
		panic(compileErr.Display())
	}

	return engine
}
