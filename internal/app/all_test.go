package app_test

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	goredis "github.com/redis/go-redis/v9"
	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/internal/app"
	"github.com/spechtlabs/ai-gateway/pkg/guard/policy/policytest"
	"github.com/spechtlabs/ai-gateway/pkg/mockprovider"
	"github.com/spechtlabs/ai-gateway/pkg/state/redis"
	"github.com/spechtlabs/ai-gateway/pkg/state/redis/redistest"
	"github.com/spechtlabs/ai-gateway/pkg/store/postgres"
	"github.com/spechtlabs/ai-gateway/pkg/store/postgres/postgrestest"
	"github.com/spechtlabs/ai-gateway/web"
)

const (
	// testPostgres is the server of deploy/compose.test.yaml, as
	// postgrestest knows it.
	testPostgres = "postgres://postgres:test@localhost:5434/aigw?sslmode=disable" //nolint:gosec,golint-sl,nolintlint // The password of a throwaway server.

	// testRedis is the second Valkey of deploy/compose.test.yaml.
	testRedis = "localhost:6382"

	patience = 30 * time.Second

	// refresh is how often the gateway of a test looks for what was
	// published. A replica looks every two seconds, which TestRefreshInterval
	// pins.
	refresh = 100 * time.Millisecond
)

// gateway is a whole gateway in this process, in front of the mock.
type gateway struct {
	address string
	mock    string

	// redis is the address of the shared state.
	redis string

	// header goes with every request, to send as a program would.
	header   map[string]string
	database postgres.Settings
	stop     context.CancelFunc
	ended    chan humane.Error
}

// start runs `aigw all --migrate` on an empty database and waits until it
// answers.
func start(t *testing.T) *gateway {
	t.Helper()

	return startWith(t, func(content string) string { return content })
}

// everyone is the policy about access of these tests: everybody may use
// every model.
const everyone = "policy test.access: GatewayAccess@1\n\nwhen true {\n  models(reason: everyone, names: [\"*\"])\n}\n"

// onlyEngineers gives the models to a group that only SCIM sends, and to
// one nobody has.
const onlyEngineers = "policy test.access: GatewayAccess@1\n\nwhen \"engineers\" in user.groups {\n  models(reason: engineers, names: [\"*\"])\n}\n\n" +
	"when \"nobody-has-this\" in user.groups {\n  models(reason: nobody, names: [\"*\"])\n}\n"

// scimToken is the static token of the SCIM client in these tests.
const scimToken = "a-token-only-these-tests-know"

// startWith is start with a changed configuration.
func startWith(t *testing.T, change func(content string) string) *gateway {
	t.Helper()

	return startRuled(t, change, everyone)
}

// startRuled is startWith with another policy about access.
func startRuled(t *testing.T, change func(content string) string, access string) *gateway {
	t.Helper()

	running := launch(t, change, access, nil)
	running.awaitReady(t)

	return running
}

// launch starts the gateway and doesn't wait for it. seed fills the shared
// state before, as a deployment that ran earlier left it.
func launch(t *testing.T, change func(content string) string, access string, seed func(shared *redis.Store)) *gateway {
	t.Helper()

	redisAddress := cmp.Or(os.Getenv("AIGW_TEST_REDIS_APP"), testRedis)

	client := goredis.NewClient(&goredis.Options{Addr: redisAddress})
	defer func() { _ = client.Close() }()

	if pingErr := client.Ping(t.Context()).Err(); pingErr != nil {
		if os.Getenv("CI") != "" {
			t.Fatal(pingErr)
		}

		t.Skip("no test Valkey, start it with `mise run test:up`")
	}

	// Registered before the gateway starts, so the turn ends after it stopped.
	redistest.Alone(t, redisAddress)

	if flushErr := client.FlushDB(t.Context()).Err(); flushErr != nil {
		t.Fatal(flushErr)
	}

	if seed != nil {
		earlier := redis.New(redis.Settings{Address: redisAddress})
		seed(earlier)

		if closeErr := earlier.Close(); closeErr != nil {
			t.Fatal(closeErr)
		}
	}

	database, _ := postgrestest.Empty(t)

	server, parseErr := url.Parse(cmp.Or(os.Getenv("AIGW_TEST_POSTGRES"), testPostgres))
	if parseErr != nil {
		t.Fatal(parseErr)
	}

	password, _ := server.User.Password()

	fake := httptest.NewUnstartedServer(nil)
	mockURL := "http://" + fake.Listener.Addr().String()

	providers, mockErr := mockprovider.New(mockURL)
	if mockErr != nil {
		t.Fatal(mockErr)
	}

	fake.Config.Handler = providers.Handler()
	fake.Start()
	t.Cleanup(fake.Close)

	address := freeAddress(t)
	path := filepath.Join(t.TempDir(), "aigw.yaml")

	content := fmt.Sprintf(`development: true
server: { listen: %q, drainDelay: 0s, drainTimeout: 10s }
worker: { reapInterval: 1s }
state: { redis: { address: %q } }
store:
  postgres: { address: %q, database: %q, username: %q, password: "env://TEST_POSTGRES_PASSWORD", tls: disable }
clients: { gateway: "http://gateway.test" }
auth:
  issuers:
    - { name: mock, issuer: %q, jwksURL: %q, audiences: [%s], userClaim: sub, nameClaim: email, groupsClaim: roles, maxTokenAge: 2h }
upstreams:
  mock:
    type: mock
    baseURL: %q
    residency: global
    models:
      - { model: claude-haiku-5-5, price: { input: 0.1, output: 0.5, cacheRead: 0.01, cacheWrite: 0.125, cacheWrite1h: 0.2 } }
policies: ./policies
models:
  - { name: claude-haiku-5-5 }
`, address, redisAddress, database.Address, database.Database, database.Username, mockURL, mockURL+"/jwks", mockprovider.Audience, mockURL)

	if writeErr := os.WriteFile(path, []byte(change(content)), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}

	for name, rules := range map[string]string{"access.sigil": access, "models.sigil": policytest.Route("mock"), "translation.sigil": policytest.AnyFormat} {
		file := filepath.Join(filepath.Dir(path), "policies", name)
		if dirErr := os.MkdirAll(filepath.Dir(file), 0o700); dirErr != nil {
			t.Fatal(dirErr)
		}

		if writeErr := os.WriteFile(file, []byte(rules), 0o600); writeErr != nil {
			t.Fatal(writeErr)
		}
	}

	application := app.New(app.WithEnvironment(func(name string) (string, bool) {
		if name == "TEST_SCIM_TOKEN" {
			return scimToken, true
		}

		// 32 bytes, for the tests that seal something.
		if name == "TEST_SEALING_KEY" {
			return base64.StdEncoding.EncodeToString([]byte(strings.Repeat("k", 32))), true
		}

		return password, name == "TEST_POSTGRES_PASSWORD"
	}), app.WithRefreshInterval(refresh))

	ctx, stop := context.WithCancel(context.WithoutCancel(t.Context()))
	running := &gateway{address: "http://" + address, mock: mockURL, redis: redisAddress, database: database, stop: stop, ended: make(chan humane.Error, 1)}

	go func() { running.ended <- application.All(ctx, path, true) }()

	return running
}

// awaitReady waits until the gateway answers, and stops it with the test.
func (running *gateway) awaitReady(t *testing.T) {
	t.Helper()

	t.Cleanup(func() {
		running.stop()

		select {
		case runErr := <-running.ended:
			if runErr != nil {
				t.Errorf("the gateway did not stop cleanly: %s", runErr.Display())
			}
		case <-time.After(patience):
			t.Error("the gateway did not stop")
		}
	})

	running.eventually(t, "the gateway is ready", func() bool {
		select {
		case runErr := <-running.ended:
			running.ended <- runErr

			if runErr != nil {
				t.Fatalf("the gateway did not start: %s", runErr.Display())
			}

			t.Fatal("the gateway stopped at once")
		default:
		}

		status, _ := running.get(t, "/readyz", "")

		return status == http.StatusOK
	})

	// On an empty Redis a replica answers from memory until the jobs have set
	// up the shared state, which is another story than the one told here.
	shared := redis.New(redis.Settings{Address: running.redis})
	defer func() { _ = shared.Close() }()

	running.eventually(t, "the shared state is set up", func() bool {
		complete, readyErr := shared.Ready(t.Context())

		return readyErr == nil && complete
	})
}

func freeAddress(t *testing.T) string {
	t.Helper()

	listener, listenErr := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if listenErr != nil {
		t.Fatal(listenErr)
	}

	defer func() { _ = listener.Close() }()

	return listener.Addr().String()
}

func (gateway *gateway) eventually(t *testing.T, what string, done func() bool) {
	t.Helper()

	for deadline := time.Now().Add(patience); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if done() {
			return
		}
	}

	t.Fatalf("waited %s in vain until %s", patience, what)
}

// send returns the status and the body of an answer. A connection that
// fails counts as status 0.
func (gateway *gateway) send(t *testing.T, method, address, bearer, body string, host string) (int, string) {
	t.Helper()

	request, requestErr := http.NewRequestWithContext(t.Context(), method, address, strings.NewReader(body))
	if requestErr != nil {
		t.Fatal(requestErr)
	}

	if bearer != "" {
		request.Header.Set("Authorization", "Bearer "+bearer)
	}

	if host != "" {
		request.Host = host
	}

	request.Header.Set("Content-Type", "application/json")

	for name, value := range gateway.header {
		request.Header.Set(name, value)
	}

	client := &http.Client{Timeout: patience, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

	response, sendErr := client.Do(request)
	if sendErr != nil {
		return 0, sendErr.Error()
	}

	defer func() { _ = response.Body.Close() }()

	content, readErr := io.ReadAll(response.Body)
	if readErr != nil {
		t.Fatal(readErr)
	}

	return response.StatusCode, string(content)
}

func (gateway *gateway) get(t *testing.T, path, bearer string) (int, string) {
	t.Helper()

	return gateway.send(t, http.MethodGet, gateway.address+path, bearer, "", "")
}

// token signs in at the mock issuer.
func (gateway *gateway) token(t *testing.T, user string) string {
	t.Helper()

	status, token := gateway.send(t, http.MethodGet, gateway.mock+"/token?user="+user+"&name="+user, "", "", "")
	if status != http.StatusOK {
		t.Fatalf("the mock issuer answered %d: %s", status, token)
	}

	return token
}

// ask sends one inference request.
func (gateway *gateway) ask(t *testing.T, bearer string) {
	t.Helper()

	status, answer := gateway.send(t, http.MethodPost, gateway.address+"/v1/messages", bearer,
		`{"model":"claude-haiku-5-5","max_tokens":64,"messages":[{"role":"user","content":"hello"}]}`, "")
	if status != http.StatusOK {
		t.Fatalf("the inference API answered %d: %s", status, answer)
	}
}

// One process answers what three services answer: the inference API, the
// web UI and its API on one address, and the jobs behind it store what a
// request cost.
func TestAllAnswersOnOneAddress(t *testing.T) { //nolint:paralleltest // It starts a gateway on the shared test Valkey.
	running := start(t)
	bearer := running.token(t, "eva")

	running.ask(t, bearer)

	if status, me := running.get(t, "/api/v1/me", bearer); status != http.StatusOK || !strings.Contains(me, `"mock:eva"`) {
		t.Errorf("/api/v1/me answered %d: %s", status, me)
	}

	running.eventually(t, "the usage event is stored", func() bool {
		status, events := running.get(t, "/api/v1/usage/events", bearer)

		return status == http.StatusOK && strings.Contains(events, "claude-haiku-5-5")
	})

	// The unit tests also run where the web UI wasn't built. There its
	// address answers with a page that says so.
	page := http.StatusOK
	if !web.NewHandler().Built() {
		page = http.StatusServiceUnavailable
	}

	cases := []struct {
		name string
		path string
		host string
		want int
	}{
		{name: "the web UI", path: "/ui/", want: page},
		{name: "the address alone leads to the web UI", path: "/", want: http.StatusFound},
		{name: "an unknown path of the admin API", path: "/api/v1/nothing", want: http.StatusNotFound},
		{name: "the models of the inference API need a sign-in", path: "/v1/models", want: http.StatusUnauthorized},
		{name: "alive", path: "/healthz", want: http.StatusOK},
		{name: "the probe of the gateway it replaces", path: "/health/readiness", want: http.StatusOK},
		{name: "metrics for the scraper", path: "/metrics", want: http.StatusOK},
		{name: "no metrics on the address for people", path: "/metrics", host: "gateway.test", want: http.StatusNotFound},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if status, body := running.send(t, http.MethodGet, running.address+tc.path, "", "", tc.host); status != tc.want {
				t.Errorf("GET %s answered %d instead of %d: %.200s", tc.path, status, tc.want, body)
			}
		})
	}

	// The metrics of the roles come together.
	_, metrics := running.get(t, "/metrics", "")
	for _, family := range []string{"aigw_requests_total", "aigw_events_pending"} {
		if !strings.Contains(metrics, family) {
			t.Errorf("/metrics has no %s", family)
		}
	}
}

// A request that was answered right before the process stops is still
// stored: the process settles it, stores it and only then closes.
func TestAllStoresTheLastRequestBeforeItStops(t *testing.T) { //nolint:paralleltest // It starts a gateway on the shared test Valkey.
	running := start(t)
	bearer := running.token(t, "ole")

	running.ask(t, bearer)
	running.ask(t, bearer)
	running.stop()

	select {
	case runErr := <-running.ended:
		running.ended <- runErr

		if runErr != nil {
			t.Fatalf("the gateway did not stop cleanly: %s", runErr.Display())
		}
	case <-time.After(patience):
		t.Fatal("the gateway did not stop")
	}

	rows, queryErr := postgrestest.Connect(t, running.database).Query(t.Context(),
		`SELECT request_id::text || ' ' || kind || ' ' || user_id || ' ' || started_at::text FROM usage_events ORDER BY started_at`)
	if queryErr != nil {
		t.Fatal(queryErr)
	}

	stored, readErr := pgx.CollectRows(rows, pgx.RowTo[string])
	if readErr != nil {
		t.Fatal(readErr)
	}

	if len(stored) != 2 {
		t.Errorf("%d usage events are stored after the process stopped, instead of the 2 it answered:\n%s", len(stored), strings.Join(stored, "\n"))
	}
}

// The requests of Codex's subagents have other threads than the main agent
// and the same session. They stay in that session, and the timeline of the
// session gets each with its name and the agent that started it. The headers
// are those of pkg/identity/client/testdata/codex.json.
func TestAllKeepsSubagentsInTheirSession(t *testing.T) { //nolint:paralleltest // It starts a gateway on the shared test Valkey.
	running := start(t)
	bearer := running.token(t, "ada")

	const session, tests, unit, review = "session-1", "thread-tests", "thread-unit", "thread-review"

	for _, header := range []map[string]string{
		{"Thread-Id": session},
		{"Thread-Id": tests, "X-Codex-Parent-Thread-Id": session, "X-Openai-Subagent": "collab_spawn", "X-Codex-Turn-Metadata": `{"agent_name":"/root/tests"}`},
		{"Thread-Id": unit, "X-Codex-Parent-Thread-Id": tests, "X-Openai-Subagent": "collab_spawn", "X-Codex-Turn-Metadata": `{"agent_name":"/root/tests/unit"}`},
		{"Thread-Id": review, "X-Codex-Parent-Thread-Id": session, "X-Openai-Subagent": "review"},
	} {
		header["User-Agent"], header["Session-Id"] = "codex_exec/0.179.0 (Mac OS 26.2.0; arm64)", session
		running.header = header
		running.ask(t, bearer)
	}

	running.header = nil

	var detail struct {
		Events []struct {
			Agent       string `json:"agent"`
			AgentName   string `json:"agentName"`
			AgentParent string `json:"agentParent"`
		} `json:"events"`
	}

	running.eventually(t, "the four requests are in the session", func() bool {
		status, body := running.get(t, "/api/v1/sessions/"+session, bearer)
		if status != http.StatusOK {
			return false
		}

		if decodeErr := json.Unmarshal([]byte(body), &detail); decodeErr != nil {
			t.Fatal(decodeErr)
		}

		return len(detail.Events) == 4
	})

	got := map[string]string{}
	for _, event := range detail.Events {
		got[event.Agent] = event.AgentName + " < " + event.AgentParent
	}

	want := map[string]string{"": " < ", tests: "/root/tests < ", unit: "/root/tests/unit < " + tests, review: "review < "}
	if !maps.Equal(got, want) {
		t.Errorf("agents of the session = %v, want %v", got, want)
	}
}
