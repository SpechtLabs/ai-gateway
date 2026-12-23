package endpoint_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/mcp/endpoint"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/rpc"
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
		return endpoint.Verdict{Refused: true, Refusal: "The tool " + name + " isn't approved."}
	case strings.Contains(string(arguments), "secret"):
		return endpoint.Verdict{Arguments: json.RawMessage(strings.ReplaceAll(string(arguments), "secret", "[REDACTED]"))}
	}

	return endpoint.Verdict{}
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
