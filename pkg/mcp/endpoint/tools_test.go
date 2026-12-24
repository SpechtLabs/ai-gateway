package endpoint_test

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/spechtlabs/ai-gateway/pkg/mcp/endpoint"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/limit"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/rpc"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// fakeTools approves `echo`, refuses `whoami`, and takes the word `secret`
// out of every argument.
type fakeTools struct {
	lock   sync.Mutex
	asking []endpoint.Asking
}

func (tools *fakeTools) saw(asking endpoint.Asking) {
	tools.lock.Lock()
	defer tools.lock.Unlock()

	tools.asking = append(tools.asking, asking)
}

func (tools *fakeTools) List(_ context.Context, asking endpoint.Asking) []json.RawMessage {
	tools.saw(asking)

	return []json.RawMessage{json.RawMessage(`{"name":"echo","description":"As it was approved."}`)}
}

func (tools *fakeTools) Call(_ context.Context, asking endpoint.Asking, name string, arguments json.RawMessage) endpoint.Verdict {
	tools.saw(asking)

	switch {
	case name != "echo":
		return endpoint.Verdict{Refused: true, Refusal: "The tool " + name + " isn't approved.", Decision: state.CallDenied, Reason: "not_approved"}
	case strings.Contains(string(arguments), "secret"):
		return endpoint.Verdict{
			Arguments: json.RawMessage(strings.ReplaceAll(string(arguments), "secret", "[REDACTED]")),
			Decision:  state.CallRedacted, Reason: "secret_found", Secrets: []string{"word"},
		}
	}

	return endpoint.Verdict{}
}

// limitOf is a limit of calls per minute that counts in memory.
type limitOf struct {
	most  int
	lock  sync.Mutex
	calls map[string]int
}

func (limits *limitOf) Call(_ context.Context, user, server string) limit.Verdict {
	limits.lock.Lock()
	defer limits.lock.Unlock()

	if limits.calls == nil {
		limits.calls = map[string]int{}
	}

	limits.calls[user+" "+server]++

	return limit.Verdict{Over: limits.calls[user+" "+server] > limits.most, Limit: limits.most, Wait: 12400 * time.Millisecond}
}

// A person over the limit of a server reads how long to wait, at the
// server's own address and at the combined one, and the server isn't
// called. Other people and other servers go on.
func TestCallsOverTheLimit(t *testing.T) {
	t.Parallel()

	kept, tools := &fakeCalls{}, &fakeTools{}
	built := newStack(t, endpoint.WithLimits(&limitOf{most: 2}), endpoint.WithCalls(kept), endpoint.WithTools(tools))

	echo := func(server, token, name string) (int, string) {
		status, _, answer := built.send(t, server, token, modernHeader(rpc.MethodToolsCall), modernBody(rpc.MethodToolsCall, `"name":"`+name+`","arguments":{"text":"hello"}`))

		return status, string(answer)
	}

	for call := range 2 {
		if status, answer := echo("modern", evaToken, "echo"); status != http.StatusOK || strings.Contains(answer, `"isError":true`) {
			t.Fatalf("call %d: status %d, body %s", call, status, answer)
		}
	}

	before := len(built.modern.Received())

	for _, server := range []string{"modern", ""} {
		name := "echo"
		if server == "" {
			name = "modern_echo"
		}

		status, answer := echo(server, evaToken, name)
		if status != http.StatusOK || !strings.Contains(answer, `"isError":true`) || !strings.Contains(answer, "more than 2 times within a minute") || !strings.Contains(answer, "Wait 12 seconds") || !strings.Contains(answer, "tools of Modern") {
			t.Errorf("over the limit at %q: status %d, body %s", server, status, answer)
		}
	}

	if after := len(built.modern.Received()); after != before {
		t.Errorf("the server got %d messages for calls over the limit", after-before)
	}

	// The rules are not asked about a call that doesn't go on.
	if len(tools.asking) != 2 {
		t.Errorf("the rules were asked %d times, want only for the two calls within the limit", len(tools.asking))
	}

	last := kept.calls[len(kept.calls)-1]
	if len(kept.calls) != 4 || last.Decision != state.CallDenied || last.Reason != limit.Reason || last.Server != "modern" || last.Tool != "echo" {
		t.Errorf("the records are %+v, want the last one denied for the limit", kept.calls)
	}

	if status, answer := echo("modern", benToken, "echo"); status != http.StatusOK || strings.Contains(answer, `"isError":true`) {
		t.Errorf("another person: status %d, body %s", status, answer)
	}

	if status, answer := echo("legacy", evaToken, "echo"); status != http.StatusOK || strings.Contains(answer, `"isError":true`) {
		t.Errorf("another server: status %d, body %s", status, answer)
	}

	// A list is no call.
	if status, _, answer := built.send(t, "modern", evaToken, modernHeader(rpc.MethodToolsList), modernBody(rpc.MethodToolsList, "")); status != http.StatusOK || strings.Contains(string(answer), "within a minute") {
		t.Errorf("a list over the limit: status %d, body %s", status, answer)
	}
}

func TestToolsOfAPinnedServer(t *testing.T) {
	t.Parallel()

	const older = "2025-06-18"

	cases := []struct {
		name   string
		server string
		older  bool
		method string
		params string
		// want are parts of the answer, and unwanted parts it may not have.
		want     []string
		unwanted []string
	}{
		{
			name: "the list is what was approved", server: "pinned", method: rpc.MethodToolsList,
			want: []string{`"description":"As it was approved."`, `"ttlMs":60000`, `"cacheScope":"private"`, `"resultType":"complete"`}, unwanted: []string{"whoami", "Returns its text."},
		},
		{
			name: "an older client gets the same list, without what it doesn't know", server: "pinned-l", older: true, method: rpc.MethodToolsList,
			want: []string{`"description":"As it was approved."`}, unwanted: []string{"ttlMs", "cacheScope", "whoami"},
		},
		{
			name: "a server that isn't pinned lists for itself", server: "modern", method: rpc.MethodToolsList,
			want: []string{"Returns its text.", "whoami"}, unwanted: []string{"As it was approved."},
		},
		{name: "an approved tool is called", server: "pinned", method: rpc.MethodToolsCall, params: `"name":"echo","arguments":{"text":"hello"}`, want: []string{`"text":"hello"`}},
		{
			name: "a refused call is a result the model reads", server: "pinned", method: rpc.MethodToolsCall, params: `"name":"whoami","arguments":{}`,
			want: []string{`"isError":true`, "The tool whoami isn't approved.", `"id":7`}, unwanted: []string{`"error":`},
		},
		{
			name: "a refused call of an older client", server: "pinned-l", older: true, method: rpc.MethodToolsCall, params: `"name":"whoami","arguments":{}`,
			want: []string{`"isError":true`, "The tool whoami isn't approved."}, unwanted: []string{`"error":`, "resultType"},
		},
		{
			name: "calls of a server that isn't pinned are checked too", server: "modern", method: rpc.MethodToolsCall, params: `"name":"whoami","arguments":{}`,
			want: []string{`"isError":true`},
		},
		{
			name: "the server gets the arguments the gateway cleaned", server: "pinned", method: rpc.MethodToolsCall, params: `"name":"echo","arguments":{"text":"my secret word"}`,
			want: []string{"my [REDACTED] word"}, unwanted: []string{"secret"},
		},
		{
			name: "also from an older client to an older server", server: "pinned-l", older: true, method: rpc.MethodToolsCall, params: `"name":"echo","arguments":{"text":"my secret word"}`,
			want: []string{"my [REDACTED] word"}, unwanted: []string{"secret"},
		},
		{name: "a call without a name", server: "pinned", method: rpc.MethodToolsCall, want: []string{`"isError":true`}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			tools := &fakeTools{}
			built := newStack(t, endpoint.WithTools(tools))
			header, body := modernHeader(tc.method), modernBody(tc.method, tc.params)

			if tc.older {
				header = map[string]string{rpc.HeaderSession: built.initialize(t, tc.server), rpc.HeaderVersion: older}
				body = `{"jsonrpc":"2.0","id":7,"method":"` + tc.method + `","params":{` + tc.params + `}}`
			}

			header["User-Agent"] = "claude-cli/2.1.0 (external, cli)"

			status, _, answer := built.send(t, tc.server, evaToken, header, body)
			if status != http.StatusOK {
				t.Fatalf("status %d, body %s", status, answer)
			}

			for _, part := range tc.want {
				if !strings.Contains(string(answer), part) {
					t.Errorf("the answer lacks %s:\n%s", part, answer)
				}
			}

			for _, part := range tc.unwanted {
				if strings.Contains(string(answer), part) {
					t.Errorf("the answer has %s:\n%s", part, answer)
				}
			}

			for _, asking := range tools.asking {
				if asking.Principal.ID != "mock:eva" || asking.Server != tc.server || asking.Client.Name == "" {
					t.Errorf("the gate was asked as %+v", asking)
				}
			}
		})
	}
}

// fakeCalls keeps the records it is given.
type fakeCalls struct {
	lock  sync.Mutex
	calls []state.ToolCall
}

func (kept *fakeCalls) Record(_ context.Context, call state.ToolCall) {
	kept.lock.Lock()
	defer kept.lock.Unlock()

	kept.calls = append(kept.calls, call)
}

// TestToolCallsLeaveARecord checks that every call of a tool leaves one
// record with what the gateway decided, that nothing else leaves one, and
// that no record has anything of the arguments.
func TestToolCallsLeaveARecord(t *testing.T) {
	t.Parallel()

	const marker = "MARKER-7f3a"

	cases := []struct {
		name   string
		server string
		older  bool
		method string
		params string
		want   *state.ToolCall
	}{
		{
			name: "a call that goes through", server: "pinned", method: rpc.MethodToolsCall, params: `"name":"echo","arguments":{"text":"` + marker + `"}`,
			want: &state.ToolCall{Server: "pinned", Tool: "echo", Decision: state.CallAllowed, Status: 200, Revision: rpc.Stateless, ArgumentBytes: 22},
		},
		{
			name: "a refused call", server: "pinned", method: rpc.MethodToolsCall, params: `"name":"whoami","arguments":{}`,
			want: &state.ToolCall{Server: "pinned", Tool: "whoami", Decision: state.CallDenied, Reason: "not_approved", Status: 200, Revision: rpc.Stateless, ArgumentBytes: 2},
		},
		{
			name: "a call with something taken out", server: "pinned", method: rpc.MethodToolsCall, params: `"name":"echo","arguments":{"text":"secret ` + marker + `"}`,
			want: &state.ToolCall{Server: "pinned", Tool: "echo", Decision: state.CallRedacted, Reason: "secret_found", Secrets: []string{"word"}, Status: 200, Revision: rpc.Stateless, ArgumentBytes: 29},
		},
		{
			name: "a call in a session of an older client", server: "pinned-l", older: true, method: rpc.MethodToolsCall, params: `"name":"echo","arguments":{}`,
			want: &state.ToolCall{Server: "pinned-l", Tool: "echo", Decision: state.CallAllowed, Status: 200, Revision: "2025-06-18", ArgumentBytes: 2},
		},
		{name: "a list is no call", server: "pinned", method: rpc.MethodToolsList},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			kept := &fakeCalls{}
			built := newStack(t, endpoint.WithTools(&fakeTools{}), endpoint.WithCalls(kept))
			header, body := modernHeader(tc.method), modernBody(tc.method, tc.params)

			session := ""
			if tc.older {
				session = built.initialize(t, tc.server)
				header = map[string]string{rpc.HeaderSession: session, rpc.HeaderVersion: "2025-06-18"}
				body = `{"jsonrpc":"2.0","id":7,"method":"` + tc.method + `","params":{` + tc.params + `}}`
			}

			header["User-Agent"] = "claude-cli/2.1.0 (external, cli)"

			if status, _, answer := built.send(t, tc.server, evaToken, header, body); status != http.StatusOK {
				t.Fatalf("status %d, body %s", status, answer)
			}

			if tc.want == nil {
				if len(kept.calls) != 0 {
					t.Fatalf("it left the record %+v", kept.calls)
				}

				return
			}

			if len(kept.calls) != 1 {
				t.Fatalf("%d records, want one", len(kept.calls))
			}

			got := kept.calls[0]
			if encoded, _ := json.Marshal(got); strings.Contains(string(encoded), marker) {
				t.Errorf("the record has the argument: %s", encoded)
			}

			if got.ID == "" || got.At.IsZero() || got.User != "mock:eva" || got.Client == "" || got.Session != session {
				t.Errorf("the record = %+v", got)
			}

			want := *tc.want
			want.ID, want.At, want.User, want.Client, want.ClientVersion, want.Session, want.DurationMillis = got.ID, got.At, got.User, got.Client, got.ClientVersion, got.Session, got.DurationMillis

			if !reflect.DeepEqual(got, want) {
				t.Errorf("the record = %+v, want %+v", got, want)
			}
		})
	}
}
