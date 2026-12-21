package worker_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spechtlabs/go-otel-utils/otelzap"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/metering/cost"
	"github.com/spechtlabs/ai-gateway/pkg/state"
	statemocks "github.com/spechtlabs/ai-gateway/pkg/state/mocks"
	"github.com/spechtlabs/ai-gateway/pkg/store"
	storemocks "github.com/spechtlabs/ai-gateway/pkg/store/mocks"
	"github.com/spechtlabs/ai-gateway/pkg/telemetry/metric"
	"github.com/spechtlabs/ai-gateway/pkg/worker"
)

type database struct {
	*storemocks.Worker
	*storemocks.Documents
}

func newDatabase() *database {
	return &database{Worker: &storemocks.Worker{}, Documents: &storemocks.Documents{}}
}

func newWorker(jobs state.Jobs, options ...worker.Option) *worker.Worker {
	return worker.New("worker", jobs, &config.Config{}, otelzap.New(zap.NewNop()), options...)
}

func TestReap(t *testing.T) {
	t.Parallel()

	dead := state.Settlement{Replica: "gone", Event: state.Event{RequestID: "req_1"}}
	remembered := state.Restored{Blocked: map[string]string{"eva": "left"}}

	cases := []struct {
		name         string
		jobs         *statemocks.Jobs
		problem      humane.Error
		wantErr      bool
		wantSettled  int
		wantRestored bool
		wantWaiting  int
	}{
		{name: "charges the requests of dead replicas", jobs: &statemocks.Jobs{Dead: []state.Settlement{dead}}, wantSettled: 1},
		{name: "fills an empty Redis first", jobs: &statemocks.Jobs{Empty: true, Dead: []state.Settlement{dead}}, wantRestored: true},
		// Only the mark is gone: what waits in Redis has to be counted.
		{name: "tells Postgres which events still wait", jobs: &statemocks.Jobs{Empty: true, Waiting: []state.Charged{{ID: "1-0"}, {ID: "2-0"}}}, wantRestored: true, wantWaiting: 2},
		{name: "leaves it to another worker", jobs: &statemocks.Jobs{Empty: true, Busy: true}},
		// With Postgres away nobody knows the spend, so Redis stays closed.
		{name: "never opens it without the spend", jobs: &statemocks.Jobs{Empty: true}, problem: humane.New("Postgres is away."), wantErr: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			stored := newDatabase()
			stored.Restored, stored.Worker.Problem = remembered, tc.problem

			if reapErr := newWorker(tc.jobs, worker.WithDatabase(stored)).Reap(t.Context()); (reapErr != nil) != tc.wantErr {
				t.Fatalf("Reap() error = %v, want one: %v", reapErr, tc.wantErr)
			}

			if got := len(tc.jobs.Settled()); got != tc.wantSettled {
				t.Errorf("settled %d requests, want %d", got, tc.wantSettled)
			}

			if got := len(stored.Waiting()); got != tc.wantWaiting {
				t.Errorf("Postgres was told of %d waiting events, want %d", got, tc.wantWaiting)
			}

			filled := tc.jobs.Filled()
			if (filled != nil) != tc.wantRestored || (filled != nil && filled.Blocked["eva"] != "left") {
				t.Errorf("restored = %+v, want it: %v", filled, tc.wantRestored)
			}
		})
	}
}

func TestIngest(t *testing.T) {
	t.Parallel()

	jobs := &statemocks.Jobs{Waiting: []state.Charged{{ID: "1"}, {ID: "2"}}}
	stored := newDatabase()
	jobbed := newWorker(jobs, worker.WithDatabase(stored))

	stored.Worker.Problem = humane.New("Postgres is away.")

	if _, ingestErr := jobbed.Ingest(t.Context()); ingestErr == nil || len(jobs.Waiting) != 2 {
		t.Fatalf("error = %v with %d events waiting, want an error and both", ingestErr, len(jobs.Waiting))
	}

	stored.Worker.Problem = nil

	if count, ingestErr := jobbed.Ingest(t.Context()); ingestErr != nil || count != 2 || len(jobs.Waiting) != 0 || len(stored.Events()) != 2 {
		t.Errorf("stored %d of %d, error %v", len(stored.Events()), count, ingestErr)
	}
}

// The history of the breaker waits in Redis until Postgres has it.
func TestStoreBreaks(t *testing.T) {
	t.Parallel()

	jobs := &statemocks.Jobs{Broken: []state.Break{{ID: "1-0", Upstream: "a"}, {ID: "2-0", Upstream: "b"}}}
	stored := newDatabase()
	jobbed := newWorker(jobs, worker.WithDatabase(stored))

	stored.Worker.Problem = humane.New("Postgres is away.")

	if storeErr := jobbed.StoreBreaks(t.Context()); storeErr == nil || len(jobs.Broken) != 2 {
		t.Fatalf("error = %v with %d breaks waiting, want an error and both", storeErr, len(jobs.Broken))
	}

	stored.Worker.Problem = nil

	if storeErr := jobbed.StoreBreaks(t.Context()); storeErr != nil || len(jobs.Broken) != 0 || len(stored.Breaks()) != 2 {
		t.Errorf("stored %d with %d left, error %v", len(stored.Breaks()), len(jobs.Broken), storeErr)
	}
}

// The counts of refused requests stay in Redis until Postgres has them, and
// for a while after: a replica may still correct a minute that just ended.
func TestStoreRefusals(t *testing.T) {
	t.Parallel()

	now := time.Now()
	fresh, old := now.Add(-time.Minute).Truncate(time.Minute).Unix(), now.Add(-time.Hour).Truncate(time.Minute).Unix()
	jobs := &statemocks.Jobs{Counted: []state.Refusal{
		{Source: "r1@1", Minute: fresh, Side: state.SideRule, Code: "budget_exhausted", Count: 3},
		{Source: "r1@1", Minute: old, Side: state.SideRequest, Code: "unknown_model", Count: 1},
	}}
	stored := newDatabase()
	jobbed := newWorker(jobs, worker.WithDatabase(stored))

	stored.Worker.Problem = humane.New("Postgres is away.")

	if storeErr := jobbed.StoreRefusals(t.Context()); storeErr == nil || len(jobs.Counted) != 2 {
		t.Fatalf("error = %v with %d counts waiting, want an error and both", storeErr, len(jobs.Counted))
	}

	stored.Worker.Problem = nil

	if storeErr := jobbed.StoreRefusals(t.Context()); storeErr != nil || len(stored.Refusals()) != 2 {
		t.Fatalf("stored %d, error %v", len(stored.Refusals()), storeErr)
	}

	if len(jobs.Counted) != 1 || jobs.Counted[0].Minute != fresh {
		t.Errorf("left in Redis: %+v, want the minute that can still change", jobs.Counted)
	}
}

func TestPublishDocuments(t *testing.T) {
	t.Parallel()

	content := "good"
	document := worker.Document{
		Name: state.DocumentLimits,
		Read: func(context.Context) ([]byte, humane.Error) { return []byte(content), nil },
		Check: func(content []byte) humane.Error {
			if string(content) == "broken" {
				return humane.New("The file is broken.")
			}

			return nil
		},
	}
	jobs, stored := &statemocks.Jobs{}, newDatabase()

	published := func(jobs *statemocks.Jobs) string {
		if publishErr := newWorker(jobs, worker.WithDatabase(stored), worker.WithDocuments(document)).PublishDocuments(t.Context()); publishErr != nil {
			t.Fatal(publishErr)
		}

		current, _ := jobs.Published(t.Context(), state.DocumentLimits)

		return string(current.Content)
	}

	if got := published(jobs); got != "good" {
		t.Fatalf("published %q", got)
	}

	content = "broken"

	if got := published(jobs); got != "good" {
		t.Errorf("a broken file replaced the valid one with %q", got)
	}

	if got := published(&statemocks.Jobs{}); got != "good" {
		t.Errorf("an empty Redis got %q, want the last valid version from the database", got)
	}
}

type prices []store.Price

func (prices prices) Current(context.Context) ([]store.Price, humane.Error) { return prices, nil }

func TestRefreshPrices(t *testing.T) {
	t.Parallel()

	input := 2.5
	jobs, stored := &statemocks.Jobs{}, newDatabase()
	found := prices{{Upstream: "bedrock", Model: "opus", Price: config.Price{Rates: config.Rates{Input: &input}}}}

	if refreshErr := newWorker(jobs, worker.WithDatabase(stored), worker.WithPrices(found)).RefreshPrices(t.Context()); refreshErr != nil {
		t.Fatal(refreshErr)
	}

	document, _ := jobs.Published(t.Context(), state.DocumentPrices)

	parsed, parseErr := worker.ParsePrices(document.Content)
	if parseErr != nil || *parsed["bedrock"]["opus"].Input != input || len(stored.Prices()) != 1 {
		t.Errorf("parsed = %v, stored = %v, error %v", parsed, stored.Prices(), parseErr)
	}
}

func TestImport(t *testing.T) {
	t.Parallel()

	now := time.Unix(1_800_000_000, 0)
	logged := func(ended time.Time) string {
		settlement, _ := json.Marshal(state.Settlement{Replica: "gone", Event: state.Event{RequestID: "req_1", Cost: 70, StartedAt: ended.Add(-time.Hour), DurationMillis: time.Hour.Milliseconds()}})

		return `{"level":"error","msg":"request could not be settled","settlement":` + string(settlement) + `}`
	}
	line := logged(now.Add(-time.Hour))

	cases := []struct {
		name    string
		log     string
		want    worker.Imported
		wantErr bool
	}{
		{name: "log lines", log: `{"msg":"hello"}` + "\n" + line + "\n" + line, want: worker.Imported{Charged: 2}},
		{name: "Cloud Logging", log: `[{"jsonPayload":` + line + `},{"textPayload":"hello"}]`, want: worker.Imported{Charged: 1}},
		{name: "just in time", log: logged(now.Add(-state.ImportWithin)), want: worker.Imported{Charged: 1}},
		{name: "too old to know", log: line + "\n" + logged(now.Add(-state.ImportWithin-time.Second)), want: worker.Imported{Charged: 1, TooOld: 1}},
		{name: "nothing", log: ""},
		{name: "no JSON", log: "hello", wantErr: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			shared := &statemocks.Store{}

			imported, importErr := worker.Import(t.Context(), shared, strings.NewReader(tc.log), func() time.Time { return now })
			if imported != tc.want || (importErr != nil) != tc.wantErr {
				t.Fatalf("Import() = %+v, %v, want %+v", imported, importErr, tc.want)
			}

			settled := shared.Settlements()
			if len(settled) != tc.want.Charged {
				t.Errorf("%d settlements arrived, want %d", len(settled), tc.want.Charged)
			}

			for _, got := range settled {
				if got.Event.RequestID != "req_1" || got.Event.Cost != 70 || !got.Late {
					t.Errorf("settled %+v", got)
				}
			}
		})
	}
}

// fullness answers with the same use for every quota.
type fullness struct {
	used, limit int64
}

func (fullness fullness) Health(_ context.Context, candidates []state.Candidate, _ time.Time) ([]state.CandidateHealth, humane.Error) {
	found := make([]state.CandidateHealth, len(candidates))
	for index := range found {
		found[index] = state.CandidateHealth{Used: fullness.used, Limit: fullness.limit}
	}

	return found, nil
}

func TestQuotaMetric(t *testing.T) {
	t.Parallel()

	meters, metersErr := metric.New(t.Context(), nil)
	if metersErr != nil {
		t.Fatal(metersErr.Display())
	}

	jobs := newWorker(&statemocks.Jobs{}, worker.WithQuotas(fullness{used: 300, limit: 400},
		worker.Quota{Model: "gpt", Candidate: state.Candidate{Upstream: "bedrock", ModelID: "vendor.gpt"}}))
	if exportErr := jobs.Export(meters); exportErr != nil {
		t.Fatal(exportErr.Display())
	}

	if watchErr := jobs.Watch(t.Context()); watchErr != nil {
		t.Fatal(watchErr.Display())
	}

	recorder := httptest.NewRecorder()
	meters.Handler().ServeHTTP(recorder, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/metrics", http.NoBody))

	found := false
	for line := range strings.Lines(recorder.Body.String()) {
		found = found || (strings.HasPrefix(line, "aigw_quota_used_ratio{") && strings.Contains(line, `model="gpt"`) &&
			strings.Contains(line, `upstream="bedrock"`) && strings.HasSuffix(strings.TrimSpace(line), " 0.75"))
	}

	if !found {
		t.Errorf("the metrics don't show 0.75 for gpt at bedrock:\n%s", recorder.Body)
	}
}

// TestSpendMetric checks that the spend of everyone is known for the day, the
// week and the month, with or without a spend alert. The dashboard shows it,
// and most configurations start without alerts.
func TestSpendMetric(t *testing.T) {
	t.Parallel()

	// A Wednesday. Monday was November 30, so the week has more than the month.
	now := time.Date(2026, time.December, 2, 12, 0, 0, 0, time.UTC)
	totals := map[string]cost.Micros{"2026-11-29": 64_000_000, "2026-11-30": 4_000_000, "2026-12-01": 2_000_000, "2026-12-02": 1_000_000}

	cases := []struct {
		name   string
		alerts []config.SpendAlert
		want   []string
	}{
		{name: "without alerts", want: []string{`aigw_spend_micros{window="day"} 1e+06`, `aigw_spend_micros{window="week"} 7e+06`, `aigw_spend_micros{window="month"} 3e+06`}},
		{
			name: "with an alert for the month", alerts: []config.SpendAlert{{Every: "month", WarnAt: 2, AlertAt: 5}},
			want: []string{`aigw_spend_micros{window="day"} 1e+06`, `aigw_spend_micros{window="month"} 3e+06`, `aigw_spend_alert{level="warn",window="month"} 1`, `aigw_spend_alert{level="alert",window="month"} 0`},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			meters, metersErr := metric.New(t.Context(), nil)
			if metersErr != nil {
				t.Fatal(metersErr.Display())
			}

			jobs := worker.New("worker", &statemocks.Jobs{Totals: totals}, &config.Config{SpendAlerts: tc.alerts}, otelzap.New(zap.NewNop()),
				worker.WithClock(func() time.Time { return now }))
			if exportErr := jobs.Export(meters); exportErr != nil {
				t.Fatal(exportErr.Display())
			}

			if watchErr := jobs.Watch(t.Context()); watchErr != nil {
				t.Fatal(watchErr.Display())
			}

			recorder := httptest.NewRecorder()
			meters.Handler().ServeHTTP(recorder, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/metrics", http.NoBody))

			for _, want := range tc.want {
				if !slices.Contains(strings.Split(recorder.Body.String(), "\n"), want) {
					t.Errorf("the metrics lack %s:\n%s", want, recorder.Body)
				}
			}
		})
	}
}

// TestEviction checks that a Redis that drops keys shows in the metrics and
// in the log, once and not with every look, and that the worker carries on.
func TestEviction(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name      string
		policy    string
		want      string
		wantWarns int
	}{
		{name: "a Redis that keeps every key", policy: state.EvictionNone, want: `aigw_redis_evicts{policy="noeviction"} 0`},
		{name: "the default of a managed Redis", policy: "volatile-lru", want: `aigw_redis_evicts{policy="volatile-lru"} 1`, wantWarns: 1},
		{name: "a Redis that drops any key", policy: "allkeys-lfu", want: `aigw_redis_evicts{policy="allkeys-lfu"} 1`, wantWarns: 1},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			meters, metersErr := metric.New(t.Context(), nil)
			if metersErr != nil {
				t.Fatal(metersErr.Display())
			}

			core, logged := observer.New(zap.WarnLevel)

			jobs := worker.New("worker", &statemocks.Jobs{Policy: tc.policy}, &config.Config{}, otelzap.New(zap.New(core)))
			if exportErr := jobs.Export(meters); exportErr != nil {
				t.Fatal(exportErr.Display())
			}

			for range 3 {
				if watchErr := jobs.Watch(t.Context()); watchErr != nil {
					t.Fatal(watchErr.Display())
				}
			}

			recorder := httptest.NewRecorder()
			meters.Handler().ServeHTTP(recorder, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/metrics", http.NoBody))

			if !slices.Contains(strings.Split(recorder.Body.String(), "\n"), tc.want) {
				t.Errorf("the metrics lack %s:\n%s", tc.want, recorder.Body)
			}

			warnings := logged.FilterField(zap.String("alert", "eviction")).All()
			if len(warnings) != tc.wantWarns {
				t.Fatalf("%d warnings, want %d: %+v", len(warnings), tc.wantWarns, warnings)
			}

			if tc.wantWarns > 0 && (!strings.Contains(warnings[0].Message, tc.policy) || !strings.Contains(warnings[0].Message, "`maxmemory-policy` to `noeviction`")) {
				t.Errorf("the warning doesn't say what to do: %s", warnings[0].Message)
			}
		})
	}
}
