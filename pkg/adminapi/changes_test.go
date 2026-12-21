package adminapi

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/metering/cost"
	"github.com/spechtlabs/ai-gateway/pkg/shadow"
	"github.com/spechtlabs/ai-gateway/pkg/state"
	"github.com/spechtlabs/ai-gateway/pkg/store/postgres"
	"github.com/spechtlabs/ai-gateway/pkg/store/postgres/postgrestest"
)

const blockPath = "/api/v1/users/entra:user-1/block"

func TestBlock(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name                  string
		redisAway, storeAway  bool
		body                  string
		path                  string
		want                  int
		wantText              string
		wantBlocked, wantNote bool
	}{
		{name: "both", want: 200, wantText: `"blocked":true`, wantBlocked: true, wantNote: true},
		{name: "Redis is away", redisAway: true, want: 503, wantText: "recorded, but not in effect", wantNote: true},
		{name: "Postgres is away", storeAway: true, want: 503, wantText: "is blocked, but this could not be recorded", wantBlocked: true},
		{name: "both are away", redisAway: true, storeAway: true, want: 503, wantText: "is not blocked"},
		{name: "no reason", body: `{"reason":" "}`, want: 400, wantText: "reason"},
		{name: "no body", body: `x`, want: 400},
		{name: "a stranger", path: "/api/v1/users/entra:nobody/block", want: 404},
		{name: "someone who never sent a request", path: "/api/v1/users/scim:0192/block", want: 409, wantText: "disable them in the identity provider"},
		{name: "the same, and Postgres is away", path: "/api/v1/users/scim:0192/block", storeAway: true, want: 409, wantText: "disable them in the identity provider"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			test := newWorld()
			test.state.failing = tc.redisAway
			test.stored.People = append(test.stored.People, v1alpha1.User{ID: "scim:0192", Name: "Grace"})

			if tc.storeAway {
				test.stored.Reader.Problem, test.stored.Writer.Problem = away(), away()
			}

			if tc.body == "" {
				tc.body = `{"reason":"left"}`
			}

			if tc.path == "" {
				tc.path = blockPath
			}

			status, body := send(t, test.handler, "admin-1", http.MethodPost, tc.path, tc.body, nil)
			if status != tc.want || !strings.Contains(body, tc.wantText) {
				t.Errorf("answer = %d %s", status, body)
			}

			if _, blocked := test.state.blocked["entra:user-1"]; blocked != tc.wantBlocked || (!blocked && len(test.state.blocked) > 0) {
				t.Errorf("blocked = %v", test.state.blocked)
			}

			entries := test.stored.Recorded()
			if (len(entries) == 1) != tc.wantNote {
				t.Errorf("audit = %+v", entries)
			}

			if tc.wantNote && (entries[0].Actor != "entra:admin-1" || entries[0].Action != "user.block" || entries[0].Details["reason"] != "left") {
				t.Errorf("entry = %+v", entries[0])
			}
		})
	}
}

func TestUnblock(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		redisAway, storeAway bool
		want                 int
		stays                bool
	}{
		"both":             {want: 200},
		"Redis is away":    {redisAway: true, want: 503, stays: true},
		"Postgres is away": {storeAway: true, want: 503, stays: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			test := newWorld()
			test.state.blocked["entra:user-1"] = "left"
			test.state.failing = tc.redisAway

			if tc.storeAway {
				test.stored.Writer.Problem = away()
			}

			status, body := send(t, test.handler, "admin-1", http.MethodDelete, blockPath, "", nil)
			if _, blocked := test.state.blocked["entra:user-1"]; status != tc.want || blocked != tc.stays {
				t.Errorf("answer = %d %s, blocked = %t", status, body, blocked)
			}
		})
	}
}

// Grants go through the real store, and have to come back after Redis lost
// its data.
func TestGrants(t *testing.T) {
	t.Parallel()

	database := postgrestest.New(t, postgres.WithSessionBudgets([]string{"session"}))
	test := newWorld()
	test.handler.store = database

	seen := state.Charged{ID: "1-0", Event: state.Event{RequestID: "a", StartedAt: noon, User: "entra:user-1", Groups: []string{"user"}, Kind: state.KindFinal}}
	if ingestErr := database.Ingest(t.Context(), []state.Charged{seen}); ingestErr != nil {
		t.Fatal(ingestErr.Display())
	}

	var weekly, session v1alpha1.Grant

	for name, grant := range map[string]*v1alpha1.Grant{"weekly": &weekly, "session": &session} {
		status, body := send(t, test.handler, "admin-1", http.MethodPost, "/api/v1/grants", `{"user":"entra:user-1","budget":"`+name+`","amountMicros":5000000,"reason":"deadline"}`, nil)
		if status != http.StatusOK {
			t.Fatalf("%s = %d %s", name, status, body)
		}

		decodeInto(t, body, grant)
	}

	if monday := time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC); !weekly.ExpiresAt.Equal(monday) || !session.ExpiresAt.Equal(noon.Add(4*time.Hour)) || weekly.CreatedBy != "entra:admin-1" {
		t.Errorf("grants = %+v, %+v", weekly, session)
	}

	restored, restoreErr := database.Restore(t.Context(), noon, nil)
	if restoreErr != nil {
		t.Fatal(restoreErr.Display())
	}

	want := map[string]state.Charge{
		"weekly":  {Budget: "weekly", Start: time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC).Unix(), End: weekly.ExpiresAt.Unix()},
		"session": {Budget: "session", Start: noon.Add(-time.Hour).Unix(), End: session.ExpiresAt.Unix()},
	}
	for _, spend := range restored.Spends {
		if spend.Charge != want[spend.Charge.Budget] || spend.Granted != 5*cost.Dollar || spend.Session != (spend.Charge.Budget == "session") {
			t.Errorf("restored = %+v", spend)
		}
	}

	if len(restored.Spends) != 2 {
		t.Errorf("%d windows restored", len(restored.Spends))
	}

	// Redis is away, so the grant has to stay everywhere.
	test.state.failing = true

	path := "/api/v1/grants/" + url.PathEscape(session.ID)
	if status, body := send(t, test.handler, "admin-1", http.MethodDelete, path, "", nil); status != 503 || !strings.Contains(body, "still counts") {
		t.Errorf("with Redis away = %d %s", status, body)
	}

	test.state.failing = false

	for _, wantStatus := range []int{204, 404} {
		if status, body := send(t, test.handler, "admin-1", http.MethodDelete, path, "", nil); status != wantStatus {
			t.Errorf("delete = %d %s, want %d", status, body, wantStatus)
		}
	}

	var list v1alpha1.GrantList

	_, body := send(t, test.handler, "viewer-1", http.MethodGet, "/api/v1/grants", "", nil)
	decodeInto(t, body, &list)

	if len(list.Items) != 1 || list.Items[0].Budget != "weekly" || test.state.granted["session"] != 0 || test.state.granted["weekly"] != 5_000_000 {
		t.Errorf("grants = %s, in Redis %v", body, test.state.granted)
	}

	var log v1alpha1.AuditList

	_, body = send(t, test.handler, "viewer-1", http.MethodGet, "/api/v1/audit", "", nil)
	decodeInto(t, body, &log)

	if len(log.Items) != 3 || log.Items[0].Action != "grant.delete" || log.Items[0].Target != "entra:user-1" || log.Items[0].Actor != "entra:admin-1" {
		t.Errorf("audit = %s", body)
	}
}

func TestGrantFailures(t *testing.T) {
	t.Parallel()

	const valid = `{"user":"entra:user-1","budget":"weekly","amountMicros":5,"reason":"x"}`

	cases := []struct {
		name      string
		body      string
		storeAway bool
		failAfter int
		failing   bool
		want      int
		wantText  string
		granted   int64
	}{
		{name: "zero", body: strings.Replace(valid, ":5", ":0", 1), want: 400},
		{name: "negative", body: strings.Replace(valid, ":5", ":-5", 1), want: 400},
		{name: "two million dollars", body: strings.Replace(valid, ":5", ":2000000000000", 1), want: 400},
		{name: "no reason", body: strings.Replace(valid, `"x"`, `""`, 1), want: 400},
		{name: "an unknown budget", body: strings.Replace(valid, "weekly", "other", 1), want: 400},
		{name: "an unlimited budget", body: strings.Replace(valid, "weekly", "free", 1), want: 400},
		{name: "a stranger", body: strings.Replace(valid, "user-1", "nobody", 1), want: 404},
		{name: "Redis is away", body: valid, failing: true, want: 503, wantText: "could not be added"},
		{name: "Postgres can't write", body: valid, storeAway: true, want: 503, wantText: "taken back"},
		{name: "nothing works anymore", body: valid, storeAway: true, failAfter: 1, want: 503, wantText: "limit is raised", granted: 5},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			test := newWorld()
			test.state.failing, test.state.failAfter = tc.failing, tc.failAfter

			if tc.storeAway {
				test.stored.Writer.Problem = away()
			}

			status, body := send(t, test.handler, "admin-1", http.MethodPost, "/api/v1/grants", tc.body, nil)
			if status != tc.want || !strings.Contains(body, tc.wantText) || test.state.granted["weekly"] != tc.granted {
				t.Errorf("answer = %d %s, granted %d", status, body, test.state.granted["weekly"])
			}
		})
	}
}

func TestShadow(t *testing.T) {
	t.Parallel()

	database := postgrestest.New(t)
	test := newWorld()
	test.handler.store = database

	const order = `{"tag":"candidate","mode":"replay","samplePercent":10,"durationSeconds":3600}`

	for _, wrong := range []string{
		strings.Replace(order, "candidate", "https://evil.example", 1), strings.Replace(order, "replay", "full", 1),
		strings.Replace(order, "candidate", "policies", 1), strings.Replace(order, "{", `{"policies":"UEs=",`, 1),
		strings.Replace(order, `"tag":"candidate"`, `"tag":"policies","policies":"UEs="`, 1),
		strings.Replace(order, ":10", ":0", 1), strings.Replace(order, ":10", ":101", 1), strings.Replace(order, "3600", "5", 1),
	} {
		if status, body := send(t, test.handler, "admin-1", http.MethodPost, "/api/v1/shadow/runs", wrong, nil); status != http.StatusBadRequest {
			t.Errorf("%s = %d %s", wrong, status, body)
		}
	}

	// A run that Redis never heard of must not keep the next one away.
	test.state.failing = true

	if status, body := send(t, test.handler, "admin-1", http.MethodPost, "/api/v1/shadow/runs", order, nil); status != 503 {
		t.Errorf("with Redis away = %d %s", status, body)
	}

	test.state.failing = false

	var run v1alpha1.ShadowRun

	status, body := send(t, test.handler, "admin-1", http.MethodPost, "/api/v1/shadow/runs", order, nil)
	if status != http.StatusOK {
		t.Fatalf("start = %d %s", status, body)
	}

	decodeInto(t, body, &run)

	var published v1alpha1.ShadowRun

	decodeInto(t, string(test.state.documents[state.DocumentShadow].Content), &published)

	if published != run || !run.EndsAt.Equal(noon.Add(time.Hour)) {
		t.Errorf("published = %+v, answered %+v", published, run)
	}

	if status, _ = send(t, test.handler, "admin-1", http.MethodPost, "/api/v1/shadow/runs", order, nil); status != http.StatusConflict {
		t.Errorf("a second run = %d", status)
	}

	started := test.state.documents[state.DocumentShadow].Version

	for _, want := range []int{204, 409} {
		if status, body = send(t, test.handler, "admin-1", http.MethodDelete, "/api/v1/shadow/runs/"+run.ID, "", nil); status != want {
			t.Errorf("stop = %d %s, want %d", status, body, want)
		}
	}

	ended := test.state.documents[state.DocumentShadow]
	if current, parseErr := shadow.Parse(ended.Content); current != nil || parseErr != nil || ended.Version == started {
		t.Errorf("the replicas don't hear of the end: %+v %v", current, parseErr)
	}

	var list v1alpha1.ShadowReportList

	_, body = send(t, test.handler, "viewer-1", http.MethodGet, "/api/v1/shadow/reports", "", nil)
	decodeInto(t, body, &list)

	if len(list.Items) != 2 || list.Items[0].Differences == nil {
		t.Errorf("reports = %s", body)
	}
}

// packPolicies returns the repository's own policies as a zip file.
func packPolicies(t *testing.T) []byte {
	t.Helper()

	var packed bytes.Buffer

	archive := zip.NewWriter(&packed)
	if addErr := archive.AddFS(os.DirFS("../../policies")); addErr != nil {
		t.Fatal(addErr)
	}

	if closeErr := archive.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}

	return packed.Bytes()
}

func TestPolicyRuns(t *testing.T) {
	t.Parallel()

	test := newWorld()
	test.handler.store = postgrestest.New(t)
	packed := packPolicies(t)
	order := `{"tag":"policies","samplePercent":100,"durationSeconds":3600,"policies":"` + base64.StdEncoding.EncodeToString(packed) + `"}`

	// The policies arrive, but the run doesn't.
	test.state.failAfter = 1

	if status, body := send(t, test.handler, "admin-1", http.MethodPost, "/api/v1/shadow/runs", order, nil); status != http.StatusServiceUnavailable {
		t.Fatalf("with Redis away = %d %s", status, body)
	}

	if _, isOn := test.state.documents[state.DocumentShadow]; isOn || test.state.documents[state.DocumentCandidatePolicies].Version == "" {
		t.Error("the run was published before its policies")
	}

	test.state.failAfter = 0

	versions := map[string]bool{}

	for range 2 {
		status, body := send(t, test.handler, "admin-1", http.MethodPost, "/api/v1/shadow/runs", order, nil)
		if status != http.StatusOK {
			t.Fatalf("start = %d %s", status, body)
		}

		var run v1alpha1.ShadowRun

		decodeInto(t, body, &run)

		published := test.state.documents[state.DocumentCandidatePolicies]
		if run.Mode != shadow.ModeReplay || run.Tag != shadow.TagPolicies || !bytes.Equal(published.Content, packed) {
			t.Errorf("run = %+v, with %d bytes of policies", run, len(published.Content))
		}

		// Replicas skip a version they know, but have dropped the policies.
		if versions[published.Version] {
			t.Errorf("the version %q was used before", published.Version)
		}

		versions[published.Version] = true

		if status, body = send(t, test.handler, "admin-1", http.MethodDelete, "/api/v1/shadow/runs/"+run.ID, "", nil); status != http.StatusNoContent {
			t.Fatalf("stop = %d %s", status, body)
		}
	}

	large := `{"tag":"` + strings.Repeat("x", maxPolicyBody) + `"}`
	if status, body := send(t, test.handler, "admin-1", http.MethodPost, "/api/v1/shadow/runs", large, nil); status != http.StatusBadRequest || !strings.Contains(body, "too large") {
		t.Errorf("a large body = %d %s", status, body)
	}
}

// fakeNumbers are the numbers in the shared state.
type fakeNumbers struct {
	compared int64
}

func (fake *fakeNumbers) Report(context.Context, v1alpha1.ShadowRun) (v1alpha1.ShadowReport, humane.Error) {
	return v1alpha1.ShadowReport{Compared: fake.compared}, nil
}

func TestShadowNumbersAreKept(t *testing.T) {
	t.Parallel()

	now, numbers := noon, &fakeNumbers{compared: 5}
	test := newWorld(WithShadowNumbers(numbers), WithClock(func() time.Time { return now }))
	test.handler.store = postgrestest.New(t)

	const order = `{"tag":"candidate","samplePercent":10,"durationSeconds":3600}`
	if status, body := send(t, test.handler, "admin-1", http.MethodPost, "/api/v1/shadow/runs", order, nil); status != http.StatusOK {
		t.Fatalf("start = %d %s", status, body)
	}

	// Nobody looks for days after the run. Then the shared state forgets.
	steps := []struct {
		after    time.Duration
		compared int64
		want     int64
	}{
		{after: time.Minute, compared: 5, want: 5},
		{after: 3 * 24 * time.Hour, compared: 9, want: 9},
		{after: 4 * 24 * time.Hour, compared: 0, want: 9},
		{after: 30 * 24 * time.Hour, compared: 0, want: 9},
	}
	for _, step := range steps {
		now, numbers.compared = noon.Add(step.after), step.compared

		var list v1alpha1.ShadowReportList

		_, body := send(t, test.handler, "viewer-1", http.MethodGet, "/api/v1/shadow/reports", "", nil)
		decodeInto(t, body, &list)

		if len(list.Items) != 1 || list.Items[0].Compared != step.want || list.Items[0].Run.Tag != "candidate" {
			t.Errorf("after %s: %s", step.after, body)
		}
	}
}

func TestReads(t *testing.T) {
	t.Parallel()

	configuration := &config.Config{Budgets: []config.Budget{{Name: "weekly", Limits: []config.BudgetLimit{{User: "eva@example.com"}}}}}
	test := newWorld(WithSupport("", "https://chat.example.com/ai"),
		WithConfig(ConfigView{YAML: "a: 1\n", People: func() map[string]string { return NamedUsers(configuration, []string{"max@example.com"}) }}))

	cases := []struct {
		path string
		want []string
	}{
		{path: "/api/v1/me", want: []string{`"role":"admin"`, `"user":"entra:admin-1"`, `"support":{"name":"Support","url":"https://chat.example.com/ai"}`}},
		{path: "/api/v1/budgets/me", want: []string{`"name":"weekly","spentMicros":5,"limitMicros":100000000,"startedAt":"2026-12-14T00:00:00Z","resetsAt":"2026-12-21T00:00:00Z"`, `{"name":"session","spentMicros":5,"limitMicros":10000000}`}},
		{path: "/api/v1/users/entra:user-1/budgets", want: []string{`"user":"entra:user-1"`}},
		{path: "/api/v1/users/entra%3Auser-1", want: []string{`"name":"Eva"`}},
		{path: "/api/v1/upstreams", want: []string{
			`"name":"bedrock","type":"bedrock","mock":false,"residency":"","retention":"none"`, `"skipped":[{"model":"opus"`,
			`"name":"foundry","type":"foundry","mock":false,"residency":"","retention":"standard"`, `"pools":[{"model":"gpt","used":7,"limit":80,"configuredLimit":100}]`,
		}},
		{path: "/api/v1/models", want: []string{
			`"name":"opus"`, `"allowed":true`, `{"upstream":"bedrock","type":"bedrock","residency":"","retention":"none","skippedUntil":"2026-12-16T12:01:00Z","modelId":"o"}`,
			`"modelId":"g","pool":{"model":"g","used":7,"limit":80,"configuredLimit":100}`,
		}},
		{path: "/api/v1/models?all=true", want: []string{`"name":"fable","displayName":"","allowed":false,"grantedTo":["research"]`}},
		{path: "/api/v1/config", want: []string{"budgets.weekly: eva@example.com never signed in", "userLimits: max@example.com"}},
		{path: "/api/v1/usage/summary", want: []string{`"groupBy":["model"]`, `"from":"2026-11-17T00:00:00Z","to":"2026-12-17T00:00:00Z"`, `"items":[]`}},
		{path: "/api/v1/usage/events?cursor=7", want: []string{`"nextCursor":7`}},
	}

	for _, tc := range cases {
		status, body := send(t, test.handler, "admin-1", http.MethodGet, tc.path, "", nil)
		for _, want := range tc.want {
			if status != http.StatusOK || !strings.Contains(body, want) {
				t.Errorf("%s = %d %s, want %s", tc.path, status, body, want)
			}
		}
	}

	for _, path := range []string{
		"usage/events?q=cost:1", "usage/events?q=nothing+%3D%3D+1", "usage/events?limit=0", "usage/events?cursor=-1", "usage/events?order=x", "usage/events?from=yesterday",
		"usage/events?from=2026-12-02T00:00:00Z&to=2026-12-01T00:00:00Z", "sessions?sort=x", "sessions?scope=x",
	} {
		if status, body := send(t, test.handler, "admin-1", http.MethodGet, "/api/v1/"+path, "", nil); status != http.StatusBadRequest {
			t.Errorf("%s = %d %s", path, status, body)
		}
	}
}

func TestLines(t *testing.T) {
	t.Parallel()

	database := postgrestest.New(t)
	test := newWorld()
	test.handler.store = database

	for _, request := range []string{"a", "b"} {
		event := state.Charged{ID: "1-0", Event: state.Event{RequestID: request, StartedAt: noon, User: "entra:user-1", Kind: state.KindFinal}}
		if ingestErr := database.Ingest(t.Context(), []state.Charged{event}); ingestErr != nil {
			t.Fatal(ingestErr.Display())
		}
	}

	status, body := send(t, test.handler, "user-1", http.MethodGet, "/api/v1/usage/events", "", func(header http.Header) { header.Set("Accept", "application/x-ndjson") })
	lines := strings.Split(strings.TrimSpace(body), "\n")

	if status != http.StatusOK || len(lines) != 2 {
		t.Fatalf("answer = %d %s", status, body)
	}

	var last v1alpha1.UsageEvent

	decodeInto(t, lines[1], &last)

	if last.Cursor != 2 {
		t.Errorf("last = %+v", last)
	}
}

func TestRedact(t *testing.T) {
	t.Parallel()

	const file = `# A comment with hunter2
state:
  redis: { address: redis:6379, password: hunter2 } # more
store:
  postgres: { password: "gcp-iam://", address: db }
upstreams:
  one: { apiKey: env://KEY }
  two: { apiKey: https://user:hunter2@example.com }
sealing:
  keys:
    - { id: a, secret: hunter2 }
auth:
  login: { clientSecret: [hunter2], clientID: web }
`

	shown, redactErr := Redact([]byte(file))
	if redactErr != nil {
		t.Fatal(redactErr.Display())
	}

	if strings.Contains(shown, "hunter2") || strings.Contains(shown, "#") || strings.Count(shown, hidden) != 4 {
		t.Errorf("shown = %s", shown)
	}

	for _, kept := range []string{"gcp-iam://", "env://KEY", "redis:6379", "clientID: web"} {
		if !strings.Contains(shown, kept) {
			t.Errorf("%q is missing in %s", kept, shown)
		}
	}

	if _, brokenErr := Redact([]byte("a: [hunter2")); brokenErr == nil || strings.Contains(brokenErr.Display(), "hunter2") {
		t.Errorf("error = %v", brokenErr)
	}
}
