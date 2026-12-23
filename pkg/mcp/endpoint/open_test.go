package endpoint_test

import (
	"bufio"
	"bytes"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/spechtlabs/ai-gateway/pkg/mcp/endpoint"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/rpc"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/stop"
)

// switches are stops a test changes while requests are under way.
type switches struct {
	mutex    sync.Mutex
	off      *stop.Stop
	disabled map[string]stop.Stop
	ended    map[string]bool
	cut      map[string]string
}

func (fake *switches) change(apply func(fake *switches)) {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()

	apply(fake)
}

func (fake *switches) Off() (stop.Stop, bool) {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()

	if fake.off == nil {
		return stop.Stop{}, false
	}

	return *fake.off, true
}

func (fake *switches) Disabled(server string) (stop.Stop, bool) {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()

	item, found := fake.disabled[server]

	return item, found
}

func (fake *switches) Ended(session string) bool {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()

	return fake.ended[session]
}

// Cut cuts a person at the named server, or everywhere for "*".
func (fake *switches) Cut(user, server string, _ time.Time) bool {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()

	scope, found := fake.cut[user]

	return found && (scope == "*" || scope == server)
}

// TestWhatIsSwitchedOffIsRefused checks that a request for something an
// administrator switched off gets an answer that names the reason, and no
// status that would send a client to sign in again or open a new session.
func TestWhatIsSwitchedOffIsRefused(t *testing.T) {
	t.Parallel()

	body := modernBody(rpc.MethodToolsList, "")

	cases := []struct {
		name, server, token string
		stops               *switches
		wantStatus          int
		wantText            string
	}{
		{name: "everything is off", server: "modern", token: evaToken, stops: &switches{off: &stop.Stop{Reason: "Incident 42\r\nsee the channel"}}, wantStatus: http.StatusServiceUnavailable, wantText: "The reason they gave: Incident 42  see the channel. Nothing is wrong"},
		{name: "off without a reason", server: "modern", token: evaToken, stops: &switches{off: &stop.Stop{}}, wantStatus: http.StatusServiceUnavailable, wantText: "switched the MCP servers of this gateway off."},
		{name: "one server is off", server: "modern", token: evaToken, stops: &switches{disabled: map[string]stop.Stop{"modern": {Reason: "leak"}}}, wantStatus: http.StatusServiceUnavailable, wantText: "switched this MCP server off. The reason they gave: leak. Nothing is wrong"},
		{name: "another server is off", server: "legacy", token: evaToken, stops: &switches{disabled: map[string]stop.Stop{"modern": {}}}, wantStatus: http.StatusOK},
		// Who may not use a server is not told that it is switched off.
		{name: "off, and not theirs anyway", server: "private", token: benToken, stops: &switches{disabled: map[string]stop.Stop{"private": {Reason: "leak"}}}, wantStatus: http.StatusNotFound},
		{name: "off, and nobody signed in", server: "modern", stops: &switches{off: &stop.Stop{Reason: "incident"}}, wantStatus: http.StatusUnauthorized},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			built := newStack(t, endpoint.WithStops(tc.stops))

			status, _, answer := built.send(t, tc.server, tc.token, modernHeader(rpc.MethodToolsList), body)
			if status != tc.wantStatus || !bytes.Contains(answer, []byte(tc.wantText)) {
				t.Fatalf("status %d, want %d with %q: %s", status, tc.wantStatus, tc.wantText, answer)
			}

			if tc.wantStatus == http.StatusUnauthorized && bytes.Contains(answer, []byte("incident")) {
				t.Fatalf("somebody without a sign-in was told the reason: %s", answer)
			}
		})
	}
}

// TestAnEndedSessionIsOver checks that a client whose session was ended
// gets the answer that makes it start a new one, and that the new one
// works.
func TestAnEndedSessionIsOver(t *testing.T) {
	t.Parallel()

	stops := &switches{ended: map[string]bool{}}
	built := newStack(t, endpoint.WithStops(stops))

	held := built.initialize(t, "legacy")
	list := `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`

	if status, _, answer := built.send(t, "legacy", evaToken, map[string]string{rpc.HeaderSession: held}, list); status != http.StatusOK {
		t.Fatalf("before: status %d: %s", status, answer)
	}

	stops.change(func(fake *switches) { fake.ended[held] = true })

	if status, _, answer := built.send(t, "legacy", evaToken, map[string]string{rpc.HeaderSession: held}, list); status != http.StatusNotFound {
		t.Fatalf("after: status %d, want 404: %s", status, answer)
	}

	fresh := built.initialize(t, "legacy")
	if fresh == held {
		t.Fatal("the new session has the ID of the ended one")
	}

	if status, _, answer := built.send(t, "legacy", evaToken, map[string]string{rpc.HeaderSession: fresh}, list); status != http.StatusOK {
		t.Fatalf("new session: status %d: %s", status, answer)
	}
}

// open starts a call of the slow tool and returns once its first message
// has arrived, with a channel that says how the stream went on: "done" if
// the result arrived before it closed, "ended" if the gateway said that an
// administrator ended it, and "" if it only closed.
func (built *stack) open(t *testing.T, server, token string, header map[string]string, body string) <-chan string {
	t.Helper()

	request, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, built.gateway.URL+"/mcp/"+server, strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer "+token)

	for name, value := range header {
		request.Header.Set(name, value)
	}

	answer, sendErr := http.DefaultClient.Do(request)
	if sendErr != nil {
		t.Fatalf("sending: %v", sendErr)
	}

	t.Cleanup(func() { _ = answer.Body.Close() })

	if kind := answer.Header.Get("Content-Type"); kind != "text/event-stream" {
		t.Fatalf("content type %q", kind)
	}

	scanner := bufio.NewScanner(answer.Body)

	for scanner.Scan() {
		if strings.Contains(scanner.Text(), "notifications/progress") {
			break
		}
	}

	finished := make(chan string, 1)

	go func() { //nolint:golint-sl,nolintlint // ends with the stream, which the cleanup closes
		how := ""

		for scanner.Scan() {
			switch line := scanner.Text(); {
			case strings.Contains(line, `"done"`):
				how = "done"
			case strings.Contains(line, "An administrator ended this connection") && strings.Contains(line, `"error"`):
				how = "ended"
			}
		}

		finished <- how
	}()

	return finished
}

// TestASweepClosesOpenStreams checks that what an administrator stops
// closes the streams that are open, and no others.
func TestASweepClosesOpenStreams(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		change func(built *stack, stops *switches, session string)
		want   map[string]bool
	}{
		{name: "nothing changed", change: func(*stack, *switches, string) {}, want: map[string]bool{}},
		{name: "everything is off", change: func(_ *stack, stops *switches, _ string) { stops.off = &stop.Stop{} }, want: map[string]bool{"eva modern": true, "eva legacy": true, "ben modern": true}},
		{name: "one server is off", change: func(_ *stack, stops *switches, _ string) { stops.disabled = map[string]stop.Stop{"modern": {}} }, want: map[string]bool{"eva modern": true, "ben modern": true}},
		{name: "a session was ended", change: func(_ *stack, stops *switches, session string) { stops.ended = map[string]bool{session: true} }, want: map[string]bool{"eva legacy": true}},
		{name: "a person was cut off from one server", change: func(_ *stack, stops *switches, _ string) { stops.cut = map[string]string{"mock:eva": "modern"} }, want: map[string]bool{"eva modern": true}},
		{name: "a person was cut off from everything", change: func(_ *stack, stops *switches, _ string) { stops.cut = map[string]string{"mock:eva": "*"} }, want: map[string]bool{"eva modern": true, "eva legacy": true}},
		{name: "a person was blocked", change: func(built *stack, _ *switches, _ string) { built.blocked["mock:ben"] = "left" }, want: map[string]bool{"ben modern": true}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			stops := &switches{}
			built := newStackWith(t, 1500*time.Millisecond, endpoint.WithStops(stops))
			session := built.initialize(t, "legacy")

			streams := map[string]<-chan string{
				"eva modern": built.open(t, "modern", evaToken, modernHeader(rpc.MethodToolsCall), modernBody(rpc.MethodToolsCall, `"name":"slow"`)),
				"ben modern": built.open(t, "modern", benToken, modernHeader(rpc.MethodToolsCall), modernBody(rpc.MethodToolsCall, `"name":"slow"`)),
				"eva legacy": built.open(t, "legacy", evaToken, map[string]string{rpc.HeaderSession: session}, `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"slow"}}`),
			}

			if open := built.handler.Open(); open != len(streams) {
				t.Fatalf("%d requests under way, want %d", open, len(streams))
			}

			stops.change(func(fake *switches) { tc.change(built, fake, session) })

			started := time.Now()

			if ended := built.handler.Sweep(t.Context()); ended != len(tc.want) {
				t.Fatalf("Sweep() ended %d, want %d", ended, len(tc.want))
			}

			// A second look ends nothing twice.
			if again := built.handler.Sweep(t.Context()); again != 0 {
				t.Fatalf("Sweep() again ended %d", again)
			}

			// The cut ones first: they close at once, the others when the
			// tool is done.
			for name := range tc.want {
				if how := <-streams[name]; how != "ended" {
					t.Errorf("%s: the stream ended with %q, want the word that an administrator ended it", name, how)
				}

				if took := time.Since(started); took > time.Second {
					t.Errorf("%s: closed after %s, with the call and not with the sweep", name, took)
				}
			}

			for name, finished := range streams {
				if tc.want[name] {
					continue
				}

				if how := <-finished; how != "done" {
					t.Errorf("%s: ended with %q, and nobody stopped it", name, how)
				}
			}

			if open := built.handler.Open(); open != 0 {
				t.Fatalf("%d requests still under way", open)
			}
		})
	}
}
