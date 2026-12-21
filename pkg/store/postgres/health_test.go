package postgres_test

import (
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/state"
	"github.com/spechtlabs/ai-gateway/pkg/store"
	"github.com/spechtlabs/ai-gateway/pkg/store/filter"
	"github.com/spechtlabs/ai-gateway/pkg/store/postgres"
	"github.com/spechtlabs/ai-gateway/pkg/store/postgres/postgrestest"
)

// tried sets how a request ended and which providers it called.
func tried(at time.Duration, status int, side state.Side, upstream string, attempts ...state.Attempt) func(*state.Event) {
	return func(event *state.Event) {
		event.StartedAt, event.Status, event.Side, event.Upstream = noon.Add(at), status, side, upstream
		event.Tried, event.Attempts = attempts, len(attempts)
	}
}

func eventsOf(typed filter.Filter) store.EventFilter {
	return store.EventFilter{Filter: typed, Limit: 10}
}

func health(t *testing.T, database *postgres.Database, step time.Duration) v1alpha1.HealthReport {
	t.Helper()

	report, healthErr := database.Health(t.Context(), store.HealthFilter{From: noon, To: noon.Add(10 * time.Minute), Step: step, Now: noon.Add(10 * time.Minute)})
	if healthErr != nil {
		t.Fatal(healthErr.Display())
	}

	return report
}

// The provider page is read from totals that the worker keeps while it
// stores events. They have to say the same whether an event came once, came
// twice, or first came as the guess of a replica that died.
func TestHealth(t *testing.T) {
	t.Parallel()

	var (
		answered = state.Attempt{Upstream: "bedrock", Status: 200, Millis: 900}
		busy     = state.Attempt{Upstream: "bedrock", Kind: state.FailureServer, Status: 529, Millis: 300}
		slow     = state.Attempt{Upstream: "bedrock", Kind: state.FailureTimeout, Millis: 10_000}
		elsewere = state.Attempt{Upstream: "foundry", Status: 200, Millis: 2_200}
		slowToo  = state.Attempt{Upstream: "foundry", Kind: state.FailureTimeout, Millis: 10_000}
		badBody  = state.Attempt{Upstream: "bedrock", Status: 400, Millis: 100}
	)

	final := []state.Charged{
		charged(11, "answered", state.KindFinal, 5, 5, tried(0, 200, "", "bedrock", answered)),
		charged(12, "moved", state.KindFinal, 5, 5, tried(time.Minute, 200, "", "foundry", busy, elsewere)),
		charged(13, "lost", state.KindFinal, 0, 0, tried(2*time.Minute, 504, state.SideProvider, "foundry", slow, slowToo)),
		charged(14, "refused", state.KindFinal, 0, 0, tried(3*time.Minute, 403, state.SideRule, "")),
		charged(15, "bad", state.KindFinal, 0, 0, tried(7*time.Minute, 400, state.SideRequest, "bedrock", badBody)),
	}

	// What a worker would store for requests whose replica died: a guess,
	// which says less and counts at the first provider.
	guesses := []state.Charged{
		charged(1, "moved", state.KindEstimated, 9, 9, tried(time.Minute, 200, "", "bedrock", answered)),
		charged(2, "lost", state.KindEstimated, 9, 9, tried(2*time.Minute, 200, "", "bedrock", answered)),
	}

	want := v1alpha1.HealthReport{
		From: noon, To: noon.Add(10 * time.Minute), StepSeconds: 300,
		Buckets: []v1alpha1.HealthBucket{
			{Start: noon, Upstream: "", Requests: 1, Failed: v1alpha1.SideCounts{Rule: 1}},
			{
				Start: noon, Upstream: "bedrock", Requests: 1, Attempts: 3,
				FailedAttempts: v1alpha1.KindCounts{ServerError: 1, Timeout: 1}, Rescued: 1,
				FirstByteP50Millis: postgres.Percentile([]int64{900}, 0.5), FirstByteP95Millis: postgres.Percentile([]int64{900}, 0.95),
			},
			{
				Start: noon, Upstream: "foundry", Requests: 2, Failed: v1alpha1.SideCounts{Provider: 1}, Attempts: 2,
				FailedAttempts:     v1alpha1.KindCounts{Timeout: 1},
				FirstByteP50Millis: postgres.Percentile([]int64{2_200}, 0.5), FirstByteP95Millis: postgres.Percentile([]int64{2_200}, 0.95),
			},
			{Start: noon.Add(5 * time.Minute), Upstream: "bedrock", Requests: 1, Failed: v1alpha1.SideCounts{Request: 1}, Attempts: 1},
		},
		Failovers: []v1alpha1.Failover{
			{Model: "claude-opus-5-5", From: "bedrock", To: "", Kind: "timeout", Requests: 1, LostMillis: 20_000},
			{Model: "claude-opus-5-5", From: "bedrock", To: "foundry", Kind: "server_error", Requests: 1, LostMillis: 300},
		},
		Breaks: []v1alpha1.Break{}, Refusals: []v1alpha1.Refusal{},
	}

	cases := []struct {
		name    string
		batches [][]state.Charged
	}{
		{name: "once", batches: [][]state.Charged{final}},
		{name: "twice", batches: [][]state.Charged{final, final}},
		{name: "one by one", batches: [][]state.Charged{final[:1], final[1:2], final[2:3], final[3:]}},
		{name: "guesses first", batches: [][]state.Charged{guesses, final}},
		{name: "guesses in the same batch", batches: [][]state.Charged{append(append([]state.Charged{}, guesses...), final...)}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			database, _ := connect(t)
			for _, batch := range tc.batches {
				ingest(t, database, batch...)
			}

			if got := health(t, database, 5*time.Minute); !reflect.DeepEqual(got, want) {
				t.Errorf("report:\n got %+v\nwant %+v", got, want)
			}
		})
	}
}

// An event keeps its side and its calls, and both can be searched.
func TestEventsKeepTheirCalls(t *testing.T) {
	t.Parallel()

	database, _ := connect(t)
	ingest(t, database,
		charged(1, "moved", state.KindFinal, 5, 5, tried(0, 200, "", "foundry",
			state.Attempt{Upstream: "bedrock", Kind: state.FailureRateLimit, Status: 429, Millis: 120}, state.Attempt{Upstream: "foundry", Status: 200, Millis: 900})),
		charged(2, "lost", state.KindFinal, 0, 0, func(event *state.Event) { event.Error = "upstream_timeout" },
			tried(0, 504, state.SideProvider, "bedrock", state.Attempt{Upstream: "bedrock", Kind: state.FailureTimeout, Millis: 10_000})),
		charged(3, "fine", state.KindFinal, 5, 5, func(event *state.Event) { event.Tags = []string{"ci", "team:search"} }),
	)

	cases := []struct {
		filter string
		want   []string
	}{
		{filter: `"ci" in tags`, want: []string{"fine"}},
		{filter: `"team:search" in tags && !error`, want: []string{"fine"}},
		{filter: `"nightly" in tags`, want: []string{}},
		{filter: `side == "provider"`, want: []string{"lost"}},
		{filter: `side != "provider"`, want: []string{"moved", "fine"}},
		{filter: `error_code == "upstream_timeout"`, want: []string{"lost"}},
		{filter: `error_code startswith "upstream_"`, want: []string{"lost"}},
		{filter: `"foundry" in tried`, want: []string{"moved"}},
		{filter: `"bedrock" in tried`, want: []string{"moved", "lost"}},
		{filter: `"Bedrock" in tried && error`, want: []string{"lost"}},
	}

	for _, tc := range cases {
		t.Run(tc.filter, func(t *testing.T) {
			t.Parallel()

			events, eventsErr := database.Events(t.Context(), eventsOf(parse(t, tc.filter)))
			if eventsErr != nil {
				t.Fatal(eventsErr.Display())
			}

			got := []string{}
			for _, event := range events {
				got = append(got, event.RequestID)
			}

			want := []string{}
			for _, name := range tc.want {
				want = append(want, named(name))
			}

			slices.Sort(got)
			slices.Sort(want)

			if !slices.Equal(got, want) {
				t.Errorf("got %v, want %v", got, want)
			}
		})
	}

	// `aigw usage get` asks for totals with the same filter.
	asked := store.SummaryFilter{GroupBy: []store.Dimension{store.DimensionUpstream}}
	asked.From, asked.To, asked.Filter = noon.Add(-time.Hour), noon.Add(time.Hour), parse(t, `side == "provider" && "bedrock" in tried`)

	if rows, summaryErr := database.Summary(t.Context(), asked); summaryErr != nil || len(rows) != 1 || rows[0].Key["upstream"] != "bedrock" || rows[0].Requests != 1 {
		t.Errorf("summary = %+v, %v", rows, summaryErr)
	}

	events, _ := database.Events(t.Context(), eventsOf(parse(t, `"foundry" in tried`)))
	wantTried := []v1alpha1.Attempt{{Upstream: "bedrock", Kind: "rate_limit", Status: 429, Millis: 120}, {Upstream: "foundry", Status: 200, Millis: 900}}

	if len(events) != 1 || !reflect.DeepEqual(events[0].Tried, wantTried) || events[0].Side != "" {
		t.Errorf("events = %+v", events)
	}
}

// TestEventsSayWhatMayNotBeStored checks that the list of events knows
// which requests were under a rule of zero data retention, from their
// trace.
func TestEventsSayWhatMayNotBeStored(t *testing.T) {
	t.Parallel()

	database, _ := connect(t)
	ingest(t, database,
		charged(1, "under a rule", state.KindFinal, 5, 5, func(event *state.Event) { event.Trace = &state.Trace{ZeroRetention: true} }),
		charged(2, "free", state.KindFinal, 5, 5, func(event *state.Event) { event.Trace = &state.Trace{} }),
		charged(3, "untraced", state.KindEstimated, 5, 5),
	)

	events, eventsErr := database.Events(t.Context(), eventsOf(parse(t, "")))
	if eventsErr != nil {
		t.Fatal(eventsErr.Display())
	}

	got := map[string]string{}
	for _, event := range events {
		got[event.RequestID] = event.ContentNotKept
	}

	want := map[string]string{named("under a rule"): v1alpha1.NotKeptPolicy, named("free"): "", named("untraced"): ""}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("the events say %v, want %v", got, want)
	}
}

func TestBreaks(t *testing.T) {
	t.Parallel()

	database, _ := connect(t)

	over := state.Break{
		Upstream: "bedrock", ModelID: "x", Model: "claude-opus-5-5", OpenedAt: noon.Add(-time.Minute), Until: noon.Add(4 * time.Minute),
		Kind: state.FailureServer, Failures: 5, Status: 529, Message: "Overloaded", RequestID: "r-1",
	}
	open := state.Break{
		Upstream: "foundry", ModelID: "y", Model: "gpt", OpenedAt: noon.Add(8 * time.Minute), Until: noon.Add(13 * time.Minute),
		Kind: state.FailureTimeout, Failures: 3,
	}
	long := state.Break{Upstream: "bedrock", ModelID: "x", Model: "claude-opus-5-5", OpenedAt: noon.Add(-time.Hour), Until: noon.Add(-55 * time.Minute), Kind: state.FailureAuth, Failures: 1}

	// The model was taken out again before a request was answered there,
	// which goes on with the same break. Then one was.
	again := over
	again.Until, again.Failures, again.Status, again.Message, again.RequestID = noon.Add(9*time.Minute), 10, 500, "Broken", "r-2"

	ends := []state.Break{
		{Upstream: "bedrock", ModelID: "x", OpenedAt: over.OpenedAt, ClosedAt: noon.Add(11 * time.Minute)},
		{Upstream: "bedrock", ModelID: "x", OpenedAt: long.OpenedAt, ClosedAt: noon.Add(-50 * time.Minute)},
		// The end of a break nobody stored is dropped.
		{Upstream: "foundry", ModelID: "z", OpenedAt: noon, ClosedAt: noon.Add(time.Minute)},
	}

	// A second worker read the same lines, and an older line comes late.
	for range 2 {
		if saveErr := database.SaveBreaks(t.Context(), append([]state.Break{over, open, long, again, over}, ends...)); saveErr != nil {
			t.Fatal(saveErr.Display())
		}
	}

	closed := noon.Add(11 * time.Minute)
	want := []v1alpha1.Break{
		// The time is up, and nobody has been answered there since.
		{Upstream: "foundry", Model: "gpt", OpenedAt: noon.Add(8 * time.Minute), Until: noon.Add(13 * time.Minute), Kind: "timeout", Failures: 3},
		{
			Upstream: "bedrock", Model: "claude-opus-5-5", OpenedAt: noon.Add(-time.Minute), Until: noon.Add(9 * time.Minute), ClosedAt: &closed,
			Kind: "server_error", Failures: 10, LastStatus: 500, LastMessage: "Broken", LastRequestID: "r-2",
		},
	}

	if got := health(t, database, time.Minute).Breaks; !reflect.DeepEqual(got, want) {
		t.Errorf("breaks:\n got %+v\nwant %+v", got, want)
	}
}

// What the provider page reads leaves with the events it is about.
func TestMaintainHealth(t *testing.T) {
	t.Parallel()

	database, connection := connect(t)
	old := noon.AddDate(0, 0, -40)
	moved := []state.Attempt{{Upstream: "bedrock", Kind: state.FailureServer, Millis: 5}, {Upstream: "foundry", Status: 200, Millis: 5}}

	ingest(t, database,
		charged(1, "old", state.KindFinal, 5, 5, tried(-40*24*time.Hour, 200, "", "foundry", moved...)),
		charged(2, "new", state.KindFinal, 5, 5, tried(0, 200, "", "foundry", moved...)))

	if saveErr := database.SaveBreaks(t.Context(), []state.Break{
		{Upstream: "a", ModelID: "x", OpenedAt: old, Until: old.Add(time.Minute)}, {Upstream: "a", ModelID: "x", OpenedAt: noon, Until: noon.Add(time.Minute)},
	}); saveErr != nil {
		t.Fatal(saveErr.Display())
	}

	if maintainErr := database.Maintain(t.Context(), noon, 30*24*time.Hour); maintainErr != nil {
		t.Fatal(maintainErr.Display())
	}

	var minutes, hours, breaks int
	if scanErr := connection.QueryRow(t.Context(), `
		SELECT (SELECT count(*) FROM health_minutes), (SELECT count(*) FROM failovers_hourly), (SELECT count(*) FROM breaks)`).
		Scan(&minutes, &hours, &breaks); scanErr != nil {
		t.Fatal(scanErr)
	}

	if minutes != 2 || hours != 1 || breaks != 1 {
		t.Errorf("%d minutes, %d hours and %d breaks are left, want 2, 1 and 1", minutes, hours, breaks)
	}
}

func TestPercentile(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		millis []int64
		share  float64
		low    int64
		high   int64
	}{
		{name: "nothing", share: 0.5, low: 0, high: 0},
		{name: "one", millis: []int64{900}, share: 0.5, low: 800, high: 1_000},
		{name: "the median of two groups", millis: []int64{100, 100, 100, 4_500, 4_500}, share: 0.5, low: 50, high: 100},
		{name: "the tail", millis: []int64{100, 100, 100, 100, 100, 100, 100, 100, 100, 100, 100, 100, 100, 100, 100, 100, 100, 100, 100, 7_000}, share: 0.99, low: 6_000, high: 8_000},
		{name: "slower than every bound", millis: []int64{900_000}, share: 0.95, low: 300_000, high: 300_000},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := postgres.Percentile(tc.millis, tc.share); got < tc.low || got > tc.high {
				t.Errorf("percentile = %d, want %d to %d", got, tc.low, tc.high)
			}
		})
	}
}

// BenchmarkHealth reads the report the provider page asks for: a week in
// half hours and a month in six hours, with six providers that had traffic in
// every minute. That is 60,000 and 270,000 rows of health_minutes.
func BenchmarkHealth(b *testing.B) {
	settings, password := postgrestest.Empty(b)

	database, openErr := postgres.Open(b.Context(), settings, password)
	if openErr != nil {
		b.Fatal(openErr.Display())
	}

	b.Cleanup(database.Close)

	if migrateErr := database.Migrate(b.Context()); migrateErr != nil {
		b.Fatal(migrateErr.Display())
	}

	connection := postgrestest.Connect(b, settings)

	if _, seedErr := connection.Exec(b.Context(), `
		INSERT INTO health_minutes
		SELECT minute, 40, 1, 0, 2, 1, 44, 2, 1, 1, 0, 0, 3, 'provider-' || upstream,
		       ARRAY[0,0,1,2,3,5,8,6,4,3,2,1,1,1,1,1,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,1]::bigint[]
		FROM generate_series($1::timestamptz - interval '31 days', $1::timestamptz - interval '1 minute', interval '1 minute') AS minute,
		     generate_series(1, 6) AS upstream`, noon); seedErr != nil {
		b.Fatal(seedErr)
	}

	cases := []struct {
		name string
		span time.Duration
		step time.Duration
	}{
		{name: "a day in ten minutes", span: 24 * time.Hour, step: 10 * time.Minute},
		{name: "a week in half hours", span: 7 * 24 * time.Hour, step: 30 * time.Minute},
		{name: "a month in six hours", span: 31 * 24 * time.Hour, step: 6 * time.Hour},
	}

	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			for b.Loop() {
				report, healthErr := database.Health(b.Context(), store.HealthFilter{From: noon.Add(-tc.span), To: noon, Step: tc.step, Now: noon})
				if healthErr != nil || len(report.Buckets) != 6*int(tc.span/tc.step) {
					b.Fatalf("%d buckets, %v", len(report.Buckets), healthErr)
				}
			}
		})
	}
}

// Refused requests have no events. What the replicas counted lands in the
// bucket without an upstream, next to the requests that do have events.
func TestRefusals(t *testing.T) {
	t.Parallel()

	database, connection := connect(t)

	ingest(t, database, charged(1, "blocked", state.KindFinal, 0, 0, tried(time.Minute, 403, state.SideRule, "")))

	minute := func(offset time.Duration) int64 { return noon.Add(offset).Unix() }
	first := []state.Refusal{
		{Source: "r1@1", Minute: minute(time.Minute), Side: state.SideRule, Code: "budget_exhausted", Count: 2},
		{Source: "r2@1", Minute: minute(time.Minute), Side: state.SideRule, Code: "budget_exhausted", Count: 3},
		{Source: "r1@1", Minute: minute(2 * time.Minute), Side: state.SideRequest, Code: "sign_in_required", Count: 40},
		{Source: "r1@1", Minute: minute(7 * time.Minute), Side: state.SideGateway, Code: "state_unavailable", Count: 1},
		{Source: "r1@1", Minute: minute(-time.Minute), Side: state.SideRule, Code: "budget_exhausted", Count: 100},
		{Source: "r1@1", Minute: minute(-40 * 24 * time.Hour), Side: state.SideRule, Code: "budget_exhausted", Count: 100},
	}
	// The replica counted on, and an older count comes late from a second
	// worker.
	later := []state.Refusal{{Source: "r1@1", Minute: minute(time.Minute), Side: state.SideRule, Code: "budget_exhausted", Count: 4}}

	for _, counts := range [][]state.Refusal{first, later, first} {
		if saveErr := database.SaveRefusals(t.Context(), counts); saveErr != nil {
			t.Fatal(saveErr.Display())
		}
	}

	report := health(t, database, 5*time.Minute)

	wantBuckets := []v1alpha1.HealthBucket{
		{Start: noon, Requests: 1, Failed: v1alpha1.SideCounts{Rule: 1}, Refused: v1alpha1.SideCounts{Rule: 7, Request: 40}},
		{Start: noon.Add(5 * time.Minute), Refused: v1alpha1.SideCounts{Gateway: 1}},
	}
	if !reflect.DeepEqual(report.Buckets, wantBuckets) {
		t.Errorf("buckets:\n got %+v\nwant %+v", report.Buckets, wantBuckets)
	}

	wantRefusals := []v1alpha1.Refusal{
		{Code: "sign_in_required", Side: "request", Count: 40}, {Code: "budget_exhausted", Side: "rule", Count: 7}, {Code: "state_unavailable", Side: "gateway", Count: 1},
	}
	if !reflect.DeepEqual(report.Refusals, wantRefusals) {
		t.Errorf("refusals:\n got %+v\nwant %+v", report.Refusals, wantRefusals)
	}

	if maintainErr := database.Maintain(t.Context(), noon, 30*24*time.Hour); maintainErr != nil {
		t.Fatal(maintainErr.Display())
	}

	var left int
	if scanErr := connection.QueryRow(t.Context(), `SELECT count(*) FROM refusal_minutes`).Scan(&left); scanErr != nil || left != 5 {
		t.Errorf("%d rows are left (%v), want 5: the count from forty days ago leaves with the events of its time", left, scanErr)
	}
}
