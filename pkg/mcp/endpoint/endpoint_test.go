package endpoint_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spechtlabs/go-otel-utils/otelzap"
	"go.uber.org/zap"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/guard/policy/policytest"
	"github.com/spechtlabs/ai-gateway/pkg/identity"
	identitymocks "github.com/spechtlabs/ai-gateway/pkg/identity/mocks"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/access"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/dial"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/endpoint"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/mock"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/rpc"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/upstream"
)

const (
	evaToken = "token-eva"
	benToken = "token-ben"
)

// secret is a credential that is the same on every call.
type secret string

func (value secret) Token(context.Context) (string, humane.Error) { return string(value), nil }

// stack is a gateway in front of one fake server of each revision.
type stack struct {
	gateway *httptest.Server
	modern  *mock.Server
	legacy  *mock.Server
	blocked map[string]string
	handler *endpoint.Handler
}

func newStack(t testing.TB, options ...endpoint.Option) *stack {
	t.Helper()

	return newStackWith(t, 120*time.Millisecond, options...)
}

// newStackWith builds a stack whose tool `slow` takes the given time.
func newStackWith(t testing.TB, delay time.Duration, options ...endpoint.Option) *stack {
	t.Helper()

	built := &stack{modern: mock.NewModern(mock.WithDelay(delay)), legacy: mock.NewLegacy(mock.WithDelay(delay)), blocked: map[string]string{}}

	modern := httptest.NewServer(built.modern)
	legacy := httptest.NewServer(built.legacy)
	olderFake := mock.NewSSE(mock.WithDelay(delay))
	older := httptest.NewServer(olderFake)
	doer := dial.NewClient(dial.WithPrivate(true))

	servers := map[string]endpoint.Server{
		"modern":   {Client: upstream.New("modern", modern.URL, doer), Title: "Modern"},
		"pinned":   {Client: upstream.New("pinned", modern.URL, doer), Title: "Pinned", Pinned: true},
		"pinned-l": {Client: upstream.New("pinned-l", legacy.URL, doer), Pinned: true},
		"legacy":   {Client: upstream.New("legacy", legacy.URL, doer, upstream.WithCredential(secret("shared"), ""))},
		"older":    {Client: upstream.New("older", older.URL, doer, upstream.WithSSE())},
		"keyed":    {Client: upstream.New("keyed", modern.URL, doer, upstream.WithCredential(secret("k-1"), "x-api-key"))},
		"private":  {Client: upstream.New("private", modern.URL, doer)},
		"gone":     {Client: upstream.New("gone", "http://127.0.0.1:1", doer)},
	}

	policy := access.New(config.MCP{
		Groups:           map[string][]string{"open": {"modern", "legacy", "older", "keyed", "gone", "pinned*"}, "inner": {"private"}},
		RestrictedGroups: []string{"inner"},
	}, policytest.Engine(t, "policy test.access: GatewayAccess@1\n\nwhen true {\n  servers(reason: everyone, groups: [\"open\"])\n}\n\nwhen \"staff\" in user.groups {\n  servers(reason: staff, groups: [\"inner\"])\n}\n"))

	verifier := &identitymocks.Verifier{Principals: map[string]identity.Principal{
		evaToken: {ID: "mock:eva", Groups: []string{"staff"}},
		benToken: {ID: "mock:ben"},
	}}

	mux := http.NewServeMux()
	built.handler = endpoint.New(verifier, servers, policy, otelzap.New(zap.NewNop()),
		append([]endpoint.Option{endpoint.WithBlocked(func() map[string]string { return built.blocked })}, options...)...)
	built.handler.Register(mux)

	built.gateway = httptest.NewServer(mux)

	t.Cleanup(func() {
		built.gateway.Close()
		olderFake.Drop()
		older.Close()
		modern.Close()
		legacy.Close()
	})

	return built
}

// send posts one message and returns the status, the headers and the body.
func (built *stack) send(t *testing.T, server, token string, header map[string]string, body string) (int, http.Header, []byte) {
	t.Helper()

	// No server is the combined address.
	request, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, strings.TrimSuffix(built.gateway.URL+"/mcp/"+server, "/"), strings.NewReader(body))
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}

	for name, value := range header {
		request.Header.Set(name, value)
	}

	answer, sendErr := http.DefaultClient.Do(request)
	if sendErr != nil {
		t.Fatalf("sending: %v", sendErr)
	}

	defer func() { _ = answer.Body.Close() }()

	content, _ := io.ReadAll(answer.Body)

	return answer.StatusCode, answer.Header, content
}

func modernHeader(method string) map[string]string {
	return map[string]string{rpc.HeaderVersion: rpc.Stateless, rpc.HeaderMethod: method}
}

func modernBody(method, params string) string {
	meta := `"_meta":{"` + rpc.MetaVersion + `":"` + rpc.Stateless + `","` + rpc.MetaCapabilities + `":{}}`
	if params != "" {
		meta = params + "," + meta
	}

	return `{"jsonrpc":"2.0","id":7,"method":"` + method + `","params":{` + meta + `}}`
}

// initialize runs the handshake of an older client and returns its session.
func (built *stack) initialize(t *testing.T, server string) string {
	t.Helper()

	const token = evaToken

	status, header, body := built.send(t, server, token, nil,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`)
	if status != http.StatusOK || header.Get(rpc.HeaderSession) == "" {
		t.Fatalf("initialize: status %d, body %s", status, body)
	}

	if !strings.Contains(string(body), `"protocolVersion":"2025-06-18"`) {
		t.Fatalf("initialize didn't agree on the client's revision: %s", body)
	}

	return header.Get(rpc.HeaderSession)
}

func textOf(t *testing.T, body []byte) string {
	t.Helper()

	var result struct {
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
	}

	if decodeErr := json.Unmarshal(rpc.Last(body).Result, &result); decodeErr != nil || len(result.Content) != 1 {
		t.Fatalf("no tool result in %s", body)
	}

	return result.Content[0].Text
}

// Every pair of a client's revision and a server's revision gives the same
// tool result.
func TestAToolCallCrossesRevisions(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		server string
		modern bool
	}{
		{name: "modern client, modern server", server: "modern", modern: true},
		{name: "modern client, older server", server: "legacy", modern: true},
		{name: "older client, modern server", server: "modern"},
		{name: "older client, older server", server: "legacy"},
		{name: "modern client, server of the transport with a stream", server: "older", modern: true},
		{name: "older client, server of the transport with a stream", server: "older"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			built := newStack(t)
			header, body := modernHeader(rpc.MethodToolsCall), modernBody(rpc.MethodToolsCall, `"name":"echo","arguments":{"text":"hello"}`)

			if !tc.modern {
				header = map[string]string{rpc.HeaderSession: built.initialize(t, tc.server), rpc.HeaderVersion: "2025-06-18"}
				body = `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"echo","arguments":{"text":"hello"}}}`
			}

			status, _, answer := built.send(t, tc.server, evaToken, header, body)
			if status != http.StatusOK || textOf(t, answer) != "hello" {
				t.Fatalf("status %d, body %s", status, answer)
			}

			if !bytes.Contains(answer, []byte(`"id":7`)) {
				t.Errorf("the answer lost the request's ID: %s", answer)
			}
		})
	}
}

// The bytes of a modern client reach a modern server as they were sent.
func TestAModernRequestPassesUnchanged(t *testing.T) {
	t.Parallel()

	built := newStack(t)
	body := modernBody(rpc.MethodToolsCall, `"name":"echo",  "arguments":{"text":"spacing  stays"}`)

	if status, _, answer := built.send(t, "modern", evaToken, modernHeader(rpc.MethodToolsCall), body); status != http.StatusOK {
		t.Fatalf("status %d, body %s", status, answer)
	}

	received := built.modern.Received()
	last := received[len(received)-1]

	if string(last.Body) != body {
		t.Errorf("the server got %s", last.Body)
	}

	if last.Header.Get(rpc.HeaderName) != "echo" || last.Header.Get(rpc.HeaderMethod) != rpc.MethodToolsCall {
		t.Errorf("the server got the headers %v", last.Header)
	}

	if last.Header.Get("Authorization") != "" {
		t.Error("the client's token reached the server")
	}
}

func TestTheGatewaySendsItsOwnCredential(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		server string
		want   string
	}{
		{name: "none", server: "modern", want: ""},
		{name: "a bearer token", server: "legacy", want: "Bearer shared"},
		{name: "another header", server: "keyed", want: "k-1"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			built := newStack(t)

			status, _, answer := built.send(t, tc.server, evaToken, modernHeader(rpc.MethodToolsCall), modernBody(rpc.MethodToolsCall, `"name":"whoami"`))
			if status != http.StatusOK || textOf(t, answer) != tc.want {
				t.Fatalf("status %d, body %s", status, answer)
			}
		})
	}
}

func TestDiscoverDescribesTheServer(t *testing.T) {
	t.Parallel()

	for _, server := range []string{"modern", "legacy"} {
		t.Run(server, func(t *testing.T) {
			t.Parallel()

			built := newStack(t)

			status, _, answer := built.send(t, server, evaToken, modernHeader(rpc.MethodDiscover), modernBody(rpc.MethodDiscover, ""))
			if status != http.StatusOK {
				t.Fatalf("status %d, body %s", status, answer)
			}

			var result struct {
				Type         string                    `json:"resultType"`
				Versions     []string                  `json:"supportedVersions"`
				Capabilities map[string]map[string]any `json:"capabilities"`
				Instructions string                    `json:"instructions"`
				Scope        string                    `json:"cacheScope"`
				Meta         map[string]map[string]any `json:"_meta"`
			}

			if decodeErr := json.Unmarshal(rpc.Last(answer).Result, &result); decodeErr != nil {
				t.Fatalf("decoding %s: %v", answer, decodeErr)
			}

			if result.Type != "complete" || len(result.Versions) != 1 || result.Versions[0] != rpc.Stateless || result.Scope != "private" {
				t.Errorf("got %+v", result)
			}

			// The gateway says itself when a person's tools changed.
			if tools := result.Capabilities["tools"]; len(tools) != 1 || tools["listChanged"] != true {
				t.Errorf("capabilities %v: tools must be there, with the flag for changes and no other", result.Capabilities)
			}

			if result.Instructions != "A server for tests." || result.Meta[rpc.MetaServerInfo]["name"] != "mock-"+server {
				t.Errorf("got %+v", result)
			}
		})
	}
}

// An older server that restarts has forgotten the session. The client
// doesn't notice.
func TestAForgottenSessionIsOpenedAgain(t *testing.T) {
	t.Parallel()

	built := newStack(t)
	header := map[string]string{rpc.HeaderSession: built.initialize(t, "legacy")}
	body := `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"echo","arguments":{"text":"again"}}}`

	built.legacy.Forget()

	status, _, answer := built.send(t, "legacy", evaToken, header, body)
	if status != http.StatusOK || textOf(t, answer) != "again" {
		t.Fatalf("status %d, body %s", status, answer)
	}
}

func TestWhatIsRefused(t *testing.T) {
	t.Parallel()

	call := modernBody(rpc.MethodToolsCall, `"name":"echo","arguments":{"text":"x"}`)

	cases := []struct {
		name   string
		server string
		token  string
		header map[string]string
		body   string
		block  string
		status int
		code   int
	}{
		{name: "no token", server: "modern", header: modernHeader(rpc.MethodToolsCall), body: call, status: http.StatusUnauthorized, code: rpc.CodeInvalidRequest},
		{name: "an unknown token", server: "modern", token: "nobody", header: modernHeader(rpc.MethodToolsCall), body: call, status: http.StatusUnauthorized, code: rpc.CodeInvalidRequest},
		{name: "a blocked account", server: "modern", token: benToken, block: "mock:ben", header: modernHeader(rpc.MethodToolsCall), body: call, status: http.StatusForbidden, code: rpc.CodeInvalidRequest},
		{name: "an unknown server", server: "nope", token: evaToken, header: modernHeader(rpc.MethodToolsCall), body: call, status: http.StatusNotFound, code: rpc.CodeInvalidRequest},
		{name: "a server for others", server: "private", token: benToken, header: modernHeader(rpc.MethodToolsCall), body: call, status: http.StatusNotFound, code: rpc.CodeInvalidRequest},
		{name: "a batch", server: "modern", token: evaToken, header: modernHeader(rpc.MethodToolsCall), body: "[" + call + "]", status: http.StatusBadRequest, code: rpc.CodeParse},
		{name: "an unknown revision", server: "modern", token: evaToken, header: map[string]string{rpc.HeaderVersion: "2031-01-01"}, body: `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, status: http.StatusBadRequest, code: rpc.CodeVersion},
		{name: "a header that names another method", server: "modern", token: evaToken, header: modernHeader(rpc.MethodToolsList), body: call, status: http.StatusBadRequest, code: rpc.CodeHeaderMismatch},
		{name: "a revision only in the header", server: "modern", token: evaToken, header: modernHeader(rpc.MethodToolsList), body: `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, status: http.StatusBadRequest, code: rpc.CodeHeaderMismatch},
		{name: "no session", server: "modern", token: evaToken, body: `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, status: http.StatusBadRequest, code: rpc.CodeInvalidRequest},
		{name: "a made-up session", server: "modern", token: evaToken, header: map[string]string{rpc.HeaderSession: "s1.AAAA.BBBB"}, body: `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, status: http.StatusNotFound, code: rpc.CodeInvalidRequest},
		{name: "a server that is down", server: "gone", token: evaToken, header: modernHeader(rpc.MethodToolsCall), body: call, status: http.StatusBadGateway, code: rpc.CodeInternal},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			built := newStack(t)
			if tc.block != "" {
				built.blocked[tc.block] = "test"
			}

			status, header, answer := built.send(t, tc.server, tc.token, tc.header, tc.body)

			message, _ := rpc.Parse(answer)
			if status != tc.status || message.Error == nil || message.Error.Code != tc.code {
				t.Fatalf("status %d, body %s", status, answer)
			}

			if status == http.StatusUnauthorized && header.Get("WWW-Authenticate") == "" {
				t.Error("a 401 without WWW-Authenticate makes clients try another transport")
			}
		})
	}
}

// Somebody else's session ID is worth nothing, and so is one for another
// server.
func TestASessionBelongsToOnePersonAndServer(t *testing.T) {
	t.Parallel()

	built := newStack(t)
	held := built.initialize(t, "legacy")
	body := `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`

	if status, _, _ := built.send(t, "legacy", benToken, map[string]string{rpc.HeaderSession: held}, body); status != http.StatusNotFound {
		t.Errorf("another person got %d", status)
	}

	if status, _, _ := built.send(t, "modern", evaToken, map[string]string{rpc.HeaderSession: held}, body); status != http.StatusNotFound {
		t.Errorf("another server got %d", status)
	}

	if status, _, answer := built.send(t, "legacy", evaToken, map[string]string{rpc.HeaderSession: held}, body); status != http.StatusOK {
		t.Errorf("the owner got %d: %s", status, answer)
	}
}

// A stream reaches the client event by event, and gets comment lines
// while the server is silent.
func TestAStreamPassesAndIsKeptAlive(t *testing.T) {
	t.Parallel()

	built := newStack(t, endpoint.WithKeepAlive(20*time.Millisecond))

	request, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, built.gateway.URL+"/mcp/modern", strings.NewReader(modernBody(rpc.MethodToolsCall, `"name":"slow"`)))
	request.Header.Set("Authorization", "Bearer "+evaToken)

	for name, value := range modernHeader(rpc.MethodToolsCall) {
		request.Header.Set(name, value)
	}

	answer, sendErr := http.DefaultClient.Do(request)
	if sendErr != nil {
		t.Fatalf("sending: %v", sendErr)
	}

	defer func() { _ = answer.Body.Close() }()

	if kind := answer.Header.Get("Content-Type"); kind != "text/event-stream" {
		t.Fatalf("content type %q", kind)
	}

	var lines []string

	scanner := bufio.NewScanner(answer.Body)
	for scanner.Scan() {
		lines = append(lines, scanner.Text())
	}

	all := strings.Join(lines, "\n")
	progress, alive, done := strings.Index(all, "notifications/progress"), strings.Index(all, ": keepalive"), strings.Index(all, `"done"`)

	if progress < 0 || alive < progress || done < alive {
		t.Fatalf("want progress, then a comment, then the result, got:\n%s", all)
	}
}

func TestWhatTheGatewayAnswersItself(t *testing.T) {
	t.Parallel()

	built := newStack(t)
	held := map[string]string{rpc.HeaderSession: built.initialize(t, "legacy")}
	before := len(built.legacy.Received())

	if status, _, answer := built.send(t, "legacy", evaToken, held, `{"jsonrpc":"2.0","id":3,"method":"ping"}`); status != http.StatusOK || !bytes.Contains(answer, []byte(`"result":{}`)) {
		t.Errorf("ping: %d %s", status, answer)
	}

	if status, _, _ := built.send(t, "legacy", evaToken, held, `{"jsonrpc":"2.0","method":"notifications/initialized"}`); status != http.StatusAccepted {
		t.Errorf("initialized: %d", status)
	}

	if after := len(built.legacy.Received()); after != before {
		t.Errorf("the server got %d messages it had no use for", after-before)
	}

	request, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, built.gateway.URL+"/mcp/legacy", nil)
	request.Header.Set("Authorization", "Bearer "+evaToken)

	answer, sendErr := http.DefaultClient.Do(request)
	if sendErr != nil {
		t.Fatalf("sending: %v", sendErr)
	}

	_ = answer.Body.Close()

	// A stream belongs to a session, and this GET names none.
	if answer.StatusCode != http.StatusNotFound {
		t.Errorf("GET without a session: %d", answer.StatusCode)
	}
}
