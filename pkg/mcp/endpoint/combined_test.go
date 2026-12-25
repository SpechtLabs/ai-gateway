package endpoint_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/mcp/endpoint"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/rpc"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/stop"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// all is the combined address in the tests.
const all = ""

// listed returns the names of the tools in an answer to `tools/list`.
func listed(t *testing.T, body []byte) []string {
	t.Helper()

	var result struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}

	if decodeErr := json.Unmarshal(rpc.Last(body).Result, &result); decodeErr != nil {
		t.Fatalf("no list of tools in %s", body)
	}

	names := make([]string, 0, len(result.Tools))
	for _, tool := range result.Tools {
		names = append(names, tool.Name)
	}

	return names
}

func TestTheCombinedList(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name, token string
		older       bool
		stops       *switches
		want        string
	}{
		{
			// `gone` doesn't answer and is left out. `pinned` has what was approved.
			name: "every server of the person, in the order of their keys", token: evaToken,
			want: "keyed_echo keyed_whoami keyed_slow legacy_echo legacy_whoami legacy_slow modern_echo modern_whoami modern_slow older_echo older_whoami older_slow pinned_echo pinned-l_echo private_echo private_whoami private_slow",
		},
		{
			name: "without the servers of others", token: benToken,
			want: "keyed_echo keyed_whoami keyed_slow legacy_echo legacy_whoami legacy_slow modern_echo modern_whoami modern_slow older_echo older_whoami older_slow pinned_echo pinned-l_echo",
		},
		{
			name: "without a server that is switched off", token: benToken, stops: &switches{disabled: map[string]stop.Stop{"modern": {}, "older": {}, "keyed": {}}},
			want: "legacy_echo legacy_whoami legacy_slow pinned_echo pinned-l_echo",
		},
		{
			name: "for a client with a session", token: benToken, older: true, stops: &switches{disabled: map[string]stop.Stop{"older": {}, "keyed": {}, "legacy": {}}},
			want: "modern_echo modern_whoami modern_slow pinned_echo pinned-l_echo",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			options := []endpoint.Option{endpoint.WithTools(&fakeTools{})}
			if tc.stops != nil {
				options = append(options, endpoint.WithStops(tc.stops))
			}

			built := newStack(t, options...)
			header, body := modernHeader(rpc.MethodToolsList), modernBody(rpc.MethodToolsList, "")

			if tc.older {
				status, opened, answer := built.send(t, all, tc.token, nil,
					`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`)
				if status != http.StatusOK || !strings.Contains(string(answer), `"capabilities":{"tools":{"listChanged":true}}`) || !strings.Contains(string(answer), `"name":"aigw"`) {
					t.Fatalf("initialize: status %d, body %s", status, answer)
				}

				header = map[string]string{rpc.HeaderSession: opened.Get(rpc.HeaderSession), rpc.HeaderVersion: "2025-06-18"}
				body = `{"jsonrpc":"2.0","id":7,"method":"tools/list"}`
			}

			status, _, answer := built.send(t, all, tc.token, header, body)
			if status != http.StatusOK {
				t.Fatalf("status %d, body %s", status, answer)
			}

			if got := strings.Join(listed(t, answer), " "); got != tc.want {
				t.Errorf("got  %s\nwant %s", got, tc.want)
			}

			if strings.Contains(string(answer), "ttlMs") == tc.older {
				t.Errorf("only the modern revision has a lifetime: %s", answer)
			}

			// The same bytes on every turn: a list that changes costs the
			// client's prompt cache.
			if _, _, again := built.send(t, all, tc.token, header, body); string(again) != string(answer) {
				t.Errorf("the list differs between two requests")
			}
		})
	}
}

func TestACallAtTheCombinedAddress(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name, token, params string
		older               bool
		stops               *switches
		want                string
		wantError           bool
		// record is the server and the tool in the record of the call.
		record [2]string
	}{
		{name: "goes to the server in its name", token: evaToken, params: `"name":"modern_echo","arguments":{"text":"hello"}`, want: "hello", record: [2]string{"modern", "echo"}},
		{name: "with the server's credential", token: evaToken, params: `"name":"legacy_whoami","arguments":{}`, want: "Bearer shared", record: [2]string{"legacy", "whoami"}},
		{name: "from a client with a session", token: evaToken, older: true, params: `"name":"keyed_whoami","arguments":{}`, want: "k-1", record: [2]string{"keyed", "whoami"}},
		{name: "to a server of the older transport", token: evaToken, older: true, params: `"name":"older_echo","arguments":{"text":"over a stream"}`, want: "over a stream", record: [2]string{"older", "echo"}},
		{name: "a key with a hyphen", token: evaToken, params: `"name":"pinned-l_echo","arguments":{"text":"hello"}`, want: "hello", record: [2]string{"pinned-l", "echo"}},
		{name: "a tool with an underscore of its own", token: evaToken, params: `"name":"modern_no_such_tool","arguments":{}`, want: "Unknown tool: no_such_tool", record: [2]string{"modern", "no_such_tool"}},
		{name: "a server of somebody else", token: benToken, params: `"name":"private_echo","arguments":{"text":"hello"}`, want: "There is no tool of that name.", wantError: true, record: [2]string{"", "private_echo"}},
		{name: "a server that doesn't exist", token: evaToken, params: `"name":"nothing_echo","arguments":{}`, want: "There is no tool of that name.", wantError: true, record: [2]string{"", "nothing_echo"}},
		{name: "a name without a server", token: evaToken, params: `"name":"echo","arguments":{}`, want: "The tools of this gateway are named", wantError: true, record: [2]string{"", "echo"}},
		{
			name: "a server that is switched off", token: evaToken, params: `"name":"modern_echo","arguments":{}`, stops: &switches{disabled: map[string]stop.Stop{"modern": {Reason: "leak"}}},
			want: "An administrator switched the MCP server modern off. The reason they gave: leak.", wantError: true, record: [2]string{"", "modern_echo"},
		},
		{
			// Whoever may not use a server doesn't learn that it is off.
			name: "switched off, and not theirs", token: benToken, params: `"name":"private_echo","arguments":{}`, stops: &switches{disabled: map[string]stop.Stop{"private": {Reason: "leak"}}},
			want: "There is no tool of that name.", wantError: true, record: [2]string{"", "private_echo"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			kept := &fakeCalls{}
			options := []endpoint.Option{endpoint.WithCalls(kept)}

			if tc.stops != nil {
				options = append(options, endpoint.WithStops(tc.stops))
			}

			built := newStack(t, options...)
			header, body := modernHeader(rpc.MethodToolsCall), modernBody(rpc.MethodToolsCall, tc.params)

			if tc.older {
				_, opened, _ := built.send(t, all, tc.token, nil, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{}}}`)
				header = map[string]string{rpc.HeaderSession: opened.Get(rpc.HeaderSession), rpc.HeaderVersion: "2025-06-18"}
				body = `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{` + tc.params + `}}`
			}

			status, _, answer := built.send(t, all, tc.token, header, body)
			if status != http.StatusOK || !strings.Contains(string(answer), tc.want) || !strings.Contains(string(answer), `"id":7`) {
				t.Fatalf("status %d, body %s, want %q", status, answer, tc.want)
			}

			if strings.Contains(string(answer), `"isError":true`) != tc.wantError {
				t.Errorf("isError is not %t: %s", tc.wantError, answer)
			}

			// A call that reached no server is written down as refused.
			if nowhere := tc.record[0] == ""; len(kept.calls) == 1 && nowhere != (kept.calls[0].Decision == state.CallDenied && kept.calls[0].Reason != "") {
				t.Errorf("the record says %q with the reason %q", kept.calls[0].Decision, kept.calls[0].Reason)
			}

			if len(kept.calls) != 1 || kept.calls[0].Server != tc.record[0] || kept.calls[0].Tool != tc.record[1] || kept.calls[0].User == "" {
				t.Errorf("the record is %+v, want the server %q and the tool %q", kept.calls, tc.record[0], tc.record[1])
			}
		})
	}
}

// The rules for tools decide at the combined address as at a server's own.
func TestTheCombinedAddressAsksTheRules(t *testing.T) {
	t.Parallel()

	tools, kept := &fakeTools{}, &fakeCalls{}
	built := newStack(t, endpoint.WithTools(tools), endpoint.WithCalls(kept))

	status, _, answer := built.send(t, all, evaToken, modernHeader(rpc.MethodToolsCall), modernBody(rpc.MethodToolsCall, `"name":"modern_whoami","arguments":{}`))
	if status != http.StatusOK || !strings.Contains(textOf(t, answer), "The tool whoami isn't approved.") {
		t.Fatalf("status %d, body %s", status, answer)
	}

	if len(tools.asking) != 1 || tools.asking[0].Server != "modern" || tools.asking[0].Principal.ID != "mock:eva" {
		t.Errorf("the rules were asked %+v, want once for the server modern", tools.asking)
	}

	if len(kept.calls) != 1 || kept.calls[0].Decision != state.CallDenied || kept.calls[0].Server != "modern" {
		t.Errorf("the record is %+v, want a denied call at modern", kept.calls)
	}
}

func TestWhatTheCombinedAddressRefuses(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name, token, method string
		stops               *switches
		wantStatus          int
		want                string
	}{
		{name: "nobody signed in", method: rpc.MethodToolsList, wantStatus: http.StatusUnauthorized, want: "You are not signed in."},
		{name: "everything is off", token: evaToken, method: rpc.MethodToolsList, stops: &switches{off: &stop.Stop{Reason: "incident"}}, wantStatus: http.StatusServiceUnavailable, want: "The reason they gave: incident."},
		{name: "resources", token: evaToken, method: "resources/list", wantStatus: http.StatusNotFound, want: "for a server's resources and prompts"},
		{name: "prompts", token: evaToken, method: "prompts/list", wantStatus: http.StatusNotFound, want: "tools and nothing else"},
		{name: "what it is", token: evaToken, method: rpc.MethodDiscover, wantStatus: http.StatusOK, want: `"capabilities":{"tools":{"listChanged":true}}`},
		{name: "a ping", token: evaToken, method: rpc.MethodPing, wantStatus: http.StatusOK, want: `"result":{}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var options []endpoint.Option
			if tc.stops != nil {
				options = append(options, endpoint.WithStops(tc.stops))
			}

			built := newStack(t, options...)

			status, header, answer := built.send(t, all, tc.token, modernHeader(tc.method), modernBody(tc.method, ""))
			if status != tc.wantStatus || !strings.Contains(string(answer), tc.want) {
				t.Fatalf("status %d, body %s, want %d and %q", status, answer, tc.wantStatus, tc.want)
			}

			if tc.wantStatus == http.StatusUnauthorized && header.Get("WWW-Authenticate") != "Bearer" {
				t.Errorf("WWW-Authenticate = %q", header.Get("WWW-Authenticate"))
			}
		})
	}
}

// A session is for the address it was opened at.
func TestASessionOfTheCombinedAddressIsNoSessionOfAServer(t *testing.T) {
	t.Parallel()

	built := newStack(t)

	_, opened, _ := built.send(t, all, evaToken, nil, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{}}}`)
	combined, own := opened.Get(rpc.HeaderSession), built.initialize(t, "modern")

	list := `{"jsonrpc":"2.0","id":7,"method":"tools/list"}`

	cases := []struct{ name, server, session string }{
		{name: "the combined one at a server", server: "modern", session: combined},
		{name: "a server's at the combined address", server: all, session: own},
	}

	for _, tc := range cases {
		if status, _, answer := built.send(t, tc.server, evaToken, map[string]string{rpc.HeaderSession: tc.session, rpc.HeaderVersion: "2025-06-18"}, list); status != http.StatusNotFound {
			t.Errorf("%s: status %d, body %s", tc.name, status, answer)
		}
	}

	if status, _, answer := built.send(t, all, evaToken, map[string]string{rpc.HeaderSession: combined, rpc.HeaderVersion: "2025-06-18"}, list); status != http.StatusOK || !slices.Contains(listed(t, answer), "modern_echo") {
		t.Errorf("its own session: status %d, body %s", status, answer)
	}
}

// A server the person hasn't connected shows one tool that says how to,
// and its real tools once they have.
func TestTheCombinedListInvitesToConnect(t *testing.T) {
	t.Parallel()

	built := newPersonal(t)
	built.connect(t, "mock:eva", "legacy", "eva@tracker")

	header, body := modernHeader(rpc.MethodToolsList), modernBody(rpc.MethodToolsList, "")

	status, _, answer := built.send(t, all, evaToken, header, body)
	if status != http.StatusOK {
		t.Fatalf("status %d, body %s", status, answer)
	}

	if got := strings.Join(listed(t, answer), " "); got != "legacy_echo legacy_whoami legacy_slow modern_connect" {
		t.Errorf("got %s", got)
	}

	for _, want := range []string{"You haven't connected Tracker yet.", "https://gateway.example/ui/tools/connect?server=modern", `"ttlMs":5000`} {
		if !strings.Contains(string(answer), want) {
			t.Errorf("the list lacks %q: %s", want, answer)
		}
	}

	// Calling it says the same, and is no failure.
	call := modernBody(rpc.MethodToolsCall, `"name":"modern_connect","arguments":{}`)
	if _, _, said := built.send(t, all, evaToken, modernHeader(rpc.MethodToolsCall), call); !strings.Contains(textOf(t, said), "aigw mcp connect modern") || strings.Contains(string(said), `"isError":true`) {
		t.Errorf("the call said %s", said)
	}

	built.connect(t, "mock:eva", "modern", "eva@tracker")

	_, _, answer = built.send(t, all, evaToken, header, body)
	if got := listed(t, answer); !slices.Contains(got, "modern_echo") || slices.Contains(got, "modern_connect") || !strings.Contains(string(answer), `"ttlMs":60000`) {
		t.Errorf("after connecting: %s", answer)
	}
}
