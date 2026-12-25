package endpoint_test

import (
	"bufio"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/spechtlabs/ai-gateway/pkg/mcp/change"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/endpoint"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/rpc"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/stop"
)

const (
	toolsChanged = `"method":"notifications/tools/list_changed"`
	listenParams = `"notifications":{"toolsListChanged":true}`

	// quiet is how long a test waits to see that nothing comes.
	quiet = 400 * time.Millisecond
)

// heard is a stream a client listens on.
type heard struct {
	status int
	events chan string
}

// next returns the next message on the stream, "closed" when the stream
// ended, and "" when nothing came for a while.
func (stream heard) next(wait time.Duration) string {
	select {
	case event, open := <-stream.events:
		if !open {
			return "closed"
		}

		return event
	case <-time.After(wait): //nolint:golint-sl,nolintlint // how long the test waits for the stream to say something
		return ""
	}
}

// listen opens a stream at a server's address, or at the combined one
// for the server "". An empty body sends the GET of the older revisions.
func (built *stack) listen(t *testing.T, server, token string, header map[string]string, body string) heard {
	t.Helper()

	method, address := http.MethodGet, built.gateway.URL+"/mcp"
	if body != "" {
		method = http.MethodPost
	}

	if server != all {
		address += "/" + server
	}

	request, _ := http.NewRequestWithContext(t.Context(), method, address, strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer "+token)

	for name, value := range header {
		request.Header.Set(name, value)
	}

	answer, sendErr := http.DefaultClient.Do(request)
	if sendErr != nil {
		t.Fatalf("sending: %v", sendErr)
	}

	t.Cleanup(func() { _ = answer.Body.Close() })

	stream := heard{status: answer.StatusCode, events: make(chan string, 16)}

	go func() {
		defer close(stream.events)

		scanner := bufio.NewScanner(answer.Body)
		for scanner.Scan() {
			if message, isData := strings.CutPrefix(scanner.Text(), "data: "); isData {
				stream.events <- message
			}
		}
	}()

	return stream
}

// waitFor waits until so many clients listen: a stream is open for the
// client before the gateway has it among the ones it tells.
func (built *stack) waitFor(t *testing.T, listening int) {
	t.Helper()

	for range 400 {
		if built.handler.Listening() == listening {
			return
		}

		time.Sleep(5 * time.Millisecond) //nolint:golint-sl,nolintlint // a pause between two looks
	}

	t.Fatalf("%d clients listen, want %d", built.handler.Listening(), listening)
}

// A client hears of the changes that are its own: its tools at its
// server, or those of everybody. At the combined address it hears of
// every server.
func TestWhoHearsThatToolsChanged(t *testing.T) {
	t.Parallel()

	built := newStack(t)
	session := map[string]string{rpc.HeaderSession: built.initialize(t, "legacy")}

	_, opened, _ := built.send(t, all, evaToken, nil,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`)

	streams := map[string]heard{
		"an older client at legacy":       built.listen(t, "legacy", evaToken, session, ""),
		"an older client at the combined": built.listen(t, all, evaToken, map[string]string{rpc.HeaderSession: opened.Get(rpc.HeaderSession)}, ""),
		"a modern client at modern":       built.listen(t, "modern", evaToken, modernHeader(rpc.MethodListen), modernBody(rpc.MethodListen, listenParams)),
		"a modern client at the combined": built.listen(t, all, evaToken, modernHeader(rpc.MethodListen), modernBody(rpc.MethodListen, listenParams)),
		"another person at modern":        built.listen(t, "modern", benToken, modernHeader(rpc.MethodListen), modernBody(rpc.MethodListen, listenParams)),
		"a client that asked for nothing": built.listen(t, "modern", evaToken, modernHeader(rpc.MethodListen), modernBody(rpc.MethodListen, `"notifications":{"resourcesListChanged":true}`)),
	}

	built.waitFor(t, len(streams))

	// A modern stream starts with what the gateway agreed to.
	for name, stream := range streams {
		if stream.status != http.StatusOK {
			t.Fatalf("%s: status %d", name, stream.status)
		}

		if !strings.Contains(name, "modern client") && !strings.Contains(name, "another") && !strings.Contains(name, "nothing") {
			continue
		}

		want := `"params":{"_meta":{"io.modelcontextprotocol/subscriptionId":7},"notifications":{"toolsListChanged":true}}`
		if strings.Contains(name, "nothing") {
			want = `"notifications":{}`
		}

		if first := stream.next(time.Second); !strings.Contains(first, `"method":"notifications/subscriptions/acknowledged"`) || !strings.Contains(first, want) {
			t.Fatalf("%s: the stream began with %q, want %s", name, first, want)
		}
	}

	steps := []struct {
		name    string
		changed change.Change
		hear    []string
	}{
		{
			name: "eva signed in at legacy", changed: change.Change{User: "mock:eva", Server: "legacy"},
			hear: []string{"an older client at legacy", "an older client at the combined", "a modern client at the combined"},
		},
		{
			name: "tools of modern were approved for everybody", changed: change.Change{Server: "modern"},
			hear: []string{"an older client at the combined", "a modern client at modern", "a modern client at the combined", "another person at modern"},
		},
		{
			name: "ben lost a sign-in", changed: change.Change{User: "mock:ben", Server: "modern"},
			hear: []string{"another person at modern"},
		},
		{
			name: "MCP was switched back on", changed: change.Change{},
			hear: []string{"an older client at legacy", "an older client at the combined", "a modern client at modern", "a modern client at the combined", "another person at modern"},
		},
	}

	for _, step := range steps {
		built.handler.Changed(step.changed)

		for name, stream := range streams {
			wait, want := quiet, false
			if strings.Contains(" "+strings.Join(step.hear, " | ")+" ", name) {
				wait, want = time.Second, true
			}

			got := stream.next(wait)
			if want != strings.Contains(got, toolsChanged) {
				t.Errorf("%s: %s heard %q", step.name, name, got)
			}

			// Every message of a modern stream names the stream.
			if want && strings.Contains(name, "modern client") && !strings.Contains(got, `"io.modelcontextprotocol/subscriptionId":7`) {
				t.Errorf("%s: %s got a message without the stream's ID: %s", step.name, name, got)
			}
		}
	}
}

// Changes that come faster than a client reads are one reason to ask
// again, and the gateway never waits for a client.
func TestManyChangesAreOnePieceOfNews(t *testing.T) {
	t.Parallel()

	built := newStack(t)
	stream := built.listen(t, "legacy", evaToken, map[string]string{rpc.HeaderSession: built.initialize(t, "legacy")}, "")

	built.waitFor(t, 1)

	for range 1000 {
		built.handler.Changed(change.Change{Server: "legacy"})
	}

	count := 0
	for strings.Contains(stream.next(quiet), toolsChanged) {
		count++
	}

	if count == 0 || count > 3 {
		t.Errorf("1000 changes in a row came as %d messages, want one or two", count)
	}
}

func TestHowAStreamEnds(t *testing.T) {
	t.Parallel()

	modern := func(built *stack, _ string) heard {
		return built.listen(t, "modern", evaToken, modernHeader(rpc.MethodListen), modernBody(rpc.MethodListen, listenParams))
	}
	older := func(built *stack, session string) heard {
		return built.listen(t, "legacy", evaToken, map[string]string{rpc.HeaderSession: session}, "")
	}

	cases := []struct {
		name string
		open func(built *stack, session string) heard
		end  func(built *stack, stops *switches, session string)
		// want is the last message before the stream closes.
		want string
	}{
		{
			name: "the replica drains, with a word for a modern client", open: modern,
			end:  func(built *stack, _ *switches, _ string) { built.handler.Drain() },
			want: `"id":7,"result":{"_meta":{"io.modelcontextprotocol/subscriptionId":7},"resultType":"complete"}`,
		},
		{
			name: "the replica drains under an older client", open: older,
			end: func(built *stack, _ *switches, _ string) { built.handler.Drain() },
		},
		{
			name: "an administrator switches MCP off", open: modern,
			end: func(built *stack, stops *switches, _ string) {
				stops.change(func(fake *switches) { fake.off = &stop.Stop{Reason: "an incident"} })
				built.handler.Sweep(t.Context())
			},
			want: "An administrator ended this connection",
		},
		{
			name: "an administrator ends the session", open: older,
			end: func(built *stack, stops *switches, session string) {
				stops.change(func(fake *switches) { fake.ended = map[string]bool{session: true} })
				built.handler.Sweep(t.Context())
			},
		},
		{name: "its time is over", open: modern, want: `"resultType":"complete"`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			stops := &switches{}
			options := []endpoint.Option{endpoint.WithStops(stops)}

			if tc.end == nil {
				options = append(options, endpoint.WithListenLifetime(100*time.Millisecond))
			}

			built := newStack(t, options...)
			session := built.initialize(t, "legacy")
			stream := tc.open(built, session)

			if tc.end != nil {
				built.waitFor(t, 1)
				tc.end(built, stops, session)
			}

			last := ""

			for {
				event := stream.next(2 * time.Second)
				if event == "closed" {
					break
				}

				if event == "" {
					t.Fatal("the stream stayed open")
				}

				last = event
			}

			if tc.want == "" && strings.Contains(last, `"result"`) || !strings.Contains(last, tc.want) {
				t.Errorf("the stream ended after %q, want %q", last, tc.want)
			}

			built.waitFor(t, 0)
		})
	}
}

func TestWhoMayNotListen(t *testing.T) {
	t.Parallel()

	built := newStack(t)
	session := built.initialize(t, "legacy")

	cases := []struct {
		name   string
		server string
		token  string
		header map[string]string
		body   string
		want   int
	}{
		{name: "nobody", server: "legacy", token: "junk", header: map[string]string{rpc.HeaderSession: session}, want: http.StatusUnauthorized},
		{name: "an older client without a session", server: "legacy", token: evaToken, want: http.StatusNotFound},
		{name: "another person's session", server: "legacy", token: benToken, header: map[string]string{rpc.HeaderSession: session}, want: http.StatusNotFound},
		{name: "a session of another server", server: "modern", token: evaToken, header: map[string]string{rpc.HeaderSession: session}, want: http.StatusNotFound},
		{name: "a session of a server at the combined address", server: all, token: evaToken, header: map[string]string{rpc.HeaderSession: session}, want: http.StatusNotFound},
		{name: "a server that isn't theirs", server: "private", token: benToken, header: modernHeader(rpc.MethodListen), body: modernBody(rpc.MethodListen, listenParams), want: http.StatusNotFound},
	}

	for _, tc := range cases {
		if stream := built.listen(t, tc.server, tc.token, tc.header, tc.body); stream.status != tc.want {
			t.Errorf("%s: status %d, want %d", tc.name, stream.status, tc.want)
		}
	}

	if listening := built.handler.Listening(); listening != 0 {
		t.Errorf("%d streams are open after refusals only", listening)
	}
}

// One person can't hold a replica's connections with streams.
func TestTheStreamsOfOnePersonAreBounded(t *testing.T) {
	t.Parallel()

	built := newStack(t)
	header, body := modernHeader(rpc.MethodListen), modernBody(rpc.MethodListen, listenParams)

	for number := range 16 {
		if stream := built.listen(t, "modern", evaToken, header, body); stream.status != http.StatusOK {
			t.Fatalf("stream %s: status %d", strconv.Itoa(number), stream.status)
		}
	}

	built.waitFor(t, 16)

	if stream := built.listen(t, "modern", evaToken, header, body); stream.status != http.StatusTooManyRequests {
		t.Errorf("one stream too many: status %d, want 429", stream.status)
	}

	if stream := built.listen(t, "modern", benToken, header, body); stream.status != http.StatusOK {
		t.Errorf("another person: status %d", stream.status)
	}
}
