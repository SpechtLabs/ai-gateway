package mockprovider_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/mockprovider"
)

// clock is moved by hand.
type clock struct {
	mutex sync.Mutex
	now   time.Time
}

func (clock *clock) Now() time.Time {
	clock.mutex.Lock()
	defer clock.mutex.Unlock()

	return clock.now
}

func (clock *clock) advance(by time.Duration) {
	clock.mutex.Lock()
	defer clock.mutex.Unlock()

	clock.now = clock.now.Add(by)
}

// fixture is a running mock.
type fixture struct {
	*testing.T

	address string
	clock   *clock
}

func start(t *testing.T) fixture {
	t.Helper()

	manual := &clock{now: time.Date(2026, time.January, 1, 12, 0, 0, 0, time.UTC)}

	listener := httptest.NewUnstartedServer(nil)
	address := "http://" + listener.Listener.Addr().String()

	server, newErr := mockprovider.New(address, mockprovider.WithClock(manual.Now))
	if newErr != nil {
		t.Fatal(newErr)
	}

	listener.Config.Handler = server.Handler()
	listener.Start()
	t.Cleanup(listener.Close)

	return fixture{T: t, address: address, clock: manual}
}

type answer struct {
	status int
	header http.Header
	body   string
	err    error
}

// json returns a field of the answer.
func (answer answer) json(path string) gjson.Result { return gjson.Get(answer.body, path) }

// events returns the data of all events of a stream.
func (answer answer) events() []gjson.Result {
	var events []gjson.Result

	for line := range strings.Lines(answer.body) {
		if data, isData := strings.CutPrefix(line, "data: "); isData && gjson.Valid(data) {
			events = append(events, gjson.Parse(data))
		}
	}

	return events
}

// kinds lists the types of the events, with repeated ones only once.
func (answer answer) kinds() string {
	var kinds []string

	for _, event := range answer.events() {
		kind := event.Get("type").String()
		if len(kinds) == 0 || kinds[len(kinds)-1] != kind {
			kinds = append(kinds, kind)
		}
	}

	return strings.Join(kinds, " ")
}

func (world fixture) send(method, path, body string) answer {
	world.Helper()

	ctx, cancel := context.WithTimeout(world.Context(), 10*time.Second)
	defer cancel()

	request, requestErr := http.NewRequestWithContext(ctx, method, world.address+path, strings.NewReader(body))
	if requestErr != nil {
		world.Fatal(requestErr)
	}

	response, sendErr := http.DefaultClient.Do(request)
	if sendErr != nil {
		return answer{err: sendErr}
	}
	defer func() { _ = response.Body.Close() }()

	content, readErr := io.ReadAll(response.Body)

	return answer{status: response.StatusCode, header: response.Header, body: string(content), err: readErr}
}

func (world fixture) post(path, body string) answer {
	world.Helper()

	return world.send(http.MethodPost, path, body)
}

// put changes a control and insists that it worked.
func (world fixture) put(path, body string) {
	world.Helper()

	if changed := world.send(http.MethodPut, path, body); changed.status != http.StatusOK {
		world.Fatalf("%s: %d %s", path, changed.status, changed.body)
	}
}

func (world fixture) expect(got answer, status int, text string) {
	world.Helper()

	if got.err != nil || got.status != status || !strings.Contains(got.body, text) {
		world.Fatalf("got %d %s (%v), want %d with %q", got.status, got.body, got.err, status, text)
	}
}

func same(t *testing.T, got, want string) {
	t.Helper()

	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

// The running e2e suite depends on these numbers.
func TestDefaultProviderStaysTheSame(t *testing.T) {
	t.Parallel()

	world := start(t)
	world.put("/control/behavior", `{"chunks":100,"chunkDelayMillis":0}`)

	streamed := world.post("/v1/messages", `{"model":"claude-sonnet-5-5","max_tokens":10,"stream":true,"messages":[{"role":"user","content":"hi"}]}`)
	world.expect(streamed, http.StatusOK, "message_stop")
	same(t, streamed.kinds(), "message_start content_block_start ping content_block_delta content_block_stop message_delta message_stop")

	events := streamed.events()
	usage := events[len(events)-2].Get("usage")
	if usage.Get("input_tokens").Int() != 100 || usage.Get("cache_read_input_tokens").Int() != 1000 || usage.Get("output_tokens").Int() != 200 {
		t.Errorf("usage %s", usage)
	}

	world.expect(world.post("/v1/messages/count_tokens", `{"model":"m","messages":[]}`), http.StatusOK, `{"input_tokens":1100}`)
	world.expect(world.send(http.MethodGet, "/control/retention", ""), http.StatusOK, `{"level":"none"}`)
}

func TestReceived(t *testing.T) {
	t.Parallel()

	world := start(t)
	world.post("/a/v1/chat/completions", `{"model":"m","messages":[{"role":"user","content":"a secret"}]}`)
	world.post("/a/v1/responses", `{"model":"m","input":"nothing"}`)

	list := world.send(http.MethodGet, "/a/control/requests?contains=secret", "")
	same(t, list.json("#.format").Raw+list.json("#.status").Raw+list.json("#.contains").Raw+list.json("0.fields").Raw,
		`["chat","responses"][200,200][true,false]["messages","model"]`)

	if other := world.send(http.MethodGet, "/b/control/requests", ""); other.json("#").Int() != 0 {
		t.Errorf("another provider's calls: %s", other.body)
	}

	world.post("/control/reset", "")

	if after := world.send(http.MethodGet, "/a/control/requests", ""); after.json("#").Int() != 0 {
		t.Errorf("a reset left %s", after.body)
	}
}

func TestSearch(t *testing.T) {
	t.Parallel()

	world := start(t)
	first := world.post("/search", `{"query":"go","maxResults":2}`)

	if first.json("results.#").Int() != 2 || first.json("results.0.published").String() == "" {
		t.Errorf("results %s", first.body)
	}

	same(t, world.post("/search", `{"query":"go","maxResults":2}`).body, first.body)
	world.expect(world.send(http.MethodGet, "/control/searches", ""), http.StatusOK, `{"count":2,"queries":["go","go"]}`)
}
