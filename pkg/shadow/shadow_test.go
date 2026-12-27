package shadow_test

import (
	"context"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spechtlabs/go-otel-utils/otelzap"
	"go.opentelemetry.io/otel/trace/noop"
	"go.uber.org/zap"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/credential"
	"github.com/spechtlabs/ai-gateway/pkg/credential/static"
	"github.com/spechtlabs/ai-gateway/pkg/gateway/decide"
	"github.com/spechtlabs/ai-gateway/pkg/gateway/endpoint"
	"github.com/spechtlabs/ai-gateway/pkg/gateway/execute"
	"github.com/spechtlabs/ai-gateway/pkg/guard/policy"
	"github.com/spechtlabs/ai-gateway/pkg/guard/policy/policytest"
	"github.com/spechtlabs/ai-gateway/pkg/guard/retention"
	"github.com/spechtlabs/ai-gateway/pkg/identity"
	identitymocks "github.com/spechtlabs/ai-gateway/pkg/identity/mocks"
	"github.com/spechtlabs/ai-gateway/pkg/metering/budget"
	"github.com/spechtlabs/ai-gateway/pkg/provider"
	providermocks "github.com/spechtlabs/ai-gateway/pkg/provider/mocks"
	"github.com/spechtlabs/ai-gateway/pkg/shadow"
	"github.com/spechtlabs/ai-gateway/pkg/state"
	statemocks "github.com/spechtlabs/ai-gateway/pkg/state/mocks"
)

// counters keeps the numbers in memory.
type counters struct {
	mutex    sync.Mutex
	fields   map[string]int64
	examples map[string][]string
}

func (counters *counters) Count(_ context.Context, _ string, fields map[string]int64, example string, _ time.Duration) humane.Error {
	counters.mutex.Lock()
	defer counters.mutex.Unlock()

	for field, count := range fields {
		counters.fields[field] += count
		counters.examples[field] = append(counters.examples[field], example)
	}

	return nil
}

func (counters *counters) Counted(context.Context, string) (map[string]int64, map[string][]string, humane.Error) {
	counters.mutex.Lock()
	defer counters.mutex.Unlock()

	return maps.Clone(counters.fields), maps.Clone(counters.examples), nil
}

func settings(change func(settings *config.Config)) *config.Config {
	one, two := 1.0, 2.0
	configured := &config.Config{
		Upstreams: map[string]config.Upstream{"main": {Models: []config.UpstreamModel{{Model: "opus", ID: "vendor-opus", Price: config.Price{Rates: config.Rates{
			Input: &one, Output: &two, CacheRead: &one, CacheWrite: &one, CacheWrite1h: &one,
		}}}}}},
		ModelGroups: map[string][]string{"all": {"*"}},
		Budgets:     []config.Budget{{Name: "weekly", Window: config.Window{Type: config.WindowSession, Duration: time.Hour}, Default: &config.Limit{Dollars: 40}}},
		Models:      []config.Model{{Name: "opus"}},
	}

	if change != nil {
		change(configured)
	}

	return configured
}

var verifier = &identitymocks.Verifier{Principals: map[string]identity.Principal{"eva": {ID: "test:eva"}, "live": {ID: "google:live"}}} //nolint:gochecknoglobals // Never changes.

// rules are the policies of a gateway: everybody may use every model, at
// the one upstream. A test replaces a kind with its own.
func rules(t *testing.T, own ...string) *policy.Engine {
	t.Helper()

	sources := slices.Clone(own)

	for kind, source := range map[string]string{"GatewayAccess@1": policytest.Everyone, "GatewayModel@1": policytest.Route("main"), "GatewayTranslation@1": policytest.AnyFormat} {
		if !slices.ContainsFunc(own, func(given string) bool { return strings.Contains(given, kind) }) {
			sources = append(sources, source)
		}
	}

	slices.Sort(sources)

	return policytest.Engine(t, sources...)
}

func handler(configured *config.Config, engine *policy.Engine, store state.Store, caller provider.Provider, clock func() time.Time, options ...execute.Option) http.Handler {
	gate := retention.NewGate(nil)
	logger := otelzap.New(zap.NewNop())
	executor := execute.New(store, map[string]provider.Provider{"main": provider.NewGuarded("main", caller, gate)}, "replica",
		append([]execute.Option{execute.WithBudgets(budget.New(configured.Budgets, configured.ModelGroups)), execute.WithClock(clock)}, options...)...)

	mux := http.NewServeMux()
	endpoint.New(verifier, decide.New(configured, engine, gate, nil), executor, logger, noop.NewTracerProvider().Tracer(""), endpoint.WithClock(clock)).Register(mux)

	return mux
}

func TestShadow(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		change   func(settings *config.Config)
		rules    []string
		wantType string
		want     string
	}{
		{name: "the same version"},
		{name: "a cost bug", change: func(settings *config.Config) { *settings.Upstreams["main"].Models[0].Price.Output = 3 }, wantType: "cost", want: "opus, +33.3%"},
		{name: "another model string", change: func(settings *config.Config) { settings.Upstreams["main"].Models[0].ID = "other" }, wantType: "route", want: "opus vendor-opus -> opus other"},
		{name: "a lost access", rules: []string{"policy test.access: GatewayAccess@1\n\nwhen \"staff\" in user.groups {\n  models(reason: staff, groups: [\"all\"])\n}\n"}, wantType: "policy", want: "allow -> 403 permission_error"},
		{name: "another budget", change: func(settings *config.Config) { settings.Budgets[0].Default = &config.Limit{Dollars: 50} }, wantType: "budget", want: "other budgets or limits for opus"},
		{name: "a missing upstream", change: func(settings *config.Config) {
			settings.Upstreams = map[string]config.Upstream{"next": settings.Upstreams["main"]}
		}, rules: []string{policytest.Route("next")}, wantType: "route", want: "main is no candidate for opus anymore"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			numbers := &counters{fields: map[string]int64{}, examples: map[string][]string{}}
			logger := otelzap.New(zap.NewNop())

			candidate := httptest.NewServer(shadow.NewReplay(verifier, []string{"google:live"}, func(store state.Store, caller provider.Provider, clock func() time.Time) http.Handler {
				return handler(settings(tc.change), rules(t, tc.rules...), store, caller, clock)
			}, numbers, shadow.WithReplayLogger(logger)))
			t.Cleanup(candidate.Close)

			login := credential.NewBearer(static.New("env://TOKEN", func(string) (string, bool) { return "live", true }))
			mirror := shadow.NewMirror(map[string]shadow.Candidate{"candidate": {URL: candidate.URL, Login: login}}, numbers, logger, shadow.WithRandom(func() float64 { return 0.05 }))
			run := v1alpha1.ShadowRun{ID: "run", Tag: "candidate", Mode: shadow.ModeReplay, SamplePercent: 10, EndsAt: time.Now().Add(time.Hour)}
			mirror.Use(&run)

			go mirror.Run(t.Context())

			store := &statemocks.Store{}
			upstream := &providermocks.Provider{CallFunc: func(context.Context, provider.Call) (*provider.Response, humane.Error) {
				return &provider.Response{Status: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"type":"message","content":[],"usage":{"input_tokens":4,"output_tokens":4}}`))}, nil
			}}

			request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/messages", strings.NewReader(`{"model":"opus","messages":[{"role":"user","content":"hello"}]}`))
			request.Header.Set("Authorization", "Bearer eva")

			recorder := httptest.NewRecorder()
			handler(settings(nil), rules(t), store, upstream, time.Now, execute.WithMirror(mirror)).ServeHTTP(recorder, request)

			if recorder.Code != 200 {
				t.Fatalf("live answer = %d %s", recorder.Code, recorder.Body)
			}

			report := v1alpha1.ShadowReport{}
			for deadline := time.Now().Add(5 * time.Second); report.Compared == 0 && report.Failed == 0 && time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
				fields, examples, _ := numbers.Counted(t.Context(), "")
				report = shadow.NewReport(run, fields, examples)
			}

			if report.Compared != 1 || (tc.want == "") != (report.Identical == 1) {
				t.Fatalf("report = %+v", report)
			}

			if tc.want != "" && (len(report.Differences) != 1 || report.Differences[0].Summary != tc.want || report.Differences[0].Type != tc.wantType || report.Differences[0].Examples[0] == "") {
				t.Errorf("differences = %+v, want %s %q", report.Differences, tc.wantType, tc.want)
			}

			// The copy cost nothing and charged nobody.
			if len(upstream.Calls()) != 1 || len(store.Settlements()) != 1 {
				t.Errorf("%d provider calls and %d settlements, want one each", len(upstream.Calls()), len(store.Settlements()))
			}
		})
	}
}

// A forged copy could bring a full budget.
func TestOnlyTheGatewaySendsCopies(t *testing.T) {
	t.Parallel()

	replay := shadow.NewReplay(verifier, []string{"google:live"}, nil, nil)
	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, shadow.Path, strings.NewReader(`{}`))
	request.Header.Set("Authorization", "Bearer eva")

	recorder := httptest.NewRecorder()
	replay.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusForbidden {
		t.Errorf("status = %d, want 403", recorder.Code)
	}
}
