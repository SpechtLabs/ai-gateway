package endpoint_test

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/spechtlabs/ai-gateway/pkg/mcp/endpoint"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/rpc"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/stop"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

const (
	// searchMode is the query that puts the combined address into the
	// tool search mode.
	searchMode = "?tools=search"

	twoTools = "search_tools call_tool"
)

// sendAll sends one message to the combined address with a query.
func (built *stack) sendAll(t *testing.T, query, token string, header map[string]string, body string) (int, http.Header, []byte) {
	t.Helper()

	request, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, built.gateway.URL+"/mcp"+query, strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer "+token)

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

// asker is a client of one revision at the combined address.
type asker struct {
	built *stack
	query string
	token string
	older bool
}

// ask sends one request, after the handshake for a client with a session.
func (client asker) ask(t *testing.T, method, params string) (int, []byte) {
	t.Helper()

	header, body := modernHeader(method), modernBody(method, params)

	if client.older {
		_, opened, _ := client.built.sendAll(t, client.query, client.token, nil,
			`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{}}}`)
		header = map[string]string{rpc.HeaderSession: opened.Get(rpc.HeaderSession), rpc.HeaderVersion: "2025-06-18"}
		body = `{"jsonrpc":"2.0","id":7,"method":"` + method + `","params":{` + params + `}}`
	}

	status, _, answer := client.built.sendAll(t, client.query, client.token, header, body)

	return status, answer
}

func TestTheListInTheSearchMode(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name, query string
		older       bool
		want        string
		wantSchema  bool
	}{
		{name: "two tools in place of all", query: searchMode, want: twoTools, wantSchema: true},
		{name: "for a client with a session", query: searchMode, older: true, want: twoTools, wantSchema: true},
		{name: "next to another parameter", query: "?source=test&tools=search", want: twoTools, wantSchema: true},
		{name: "a client without the parameter gets every tool", want: "legacy_echo legacy_whoami legacy_slow modern_echo modern_whoami modern_slow older_echo older_whoami older_slow pinned_echo pinned-l_echo"},
		{name: "and so does one with another parameter", query: "?source=test", older: true, want: "legacy_echo legacy_whoami legacy_slow modern_echo modern_whoami modern_slow older_echo older_whoami older_slow pinned_echo pinned-l_echo"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			built := newStack(t, endpoint.WithTools(&fakeTools{}), endpoint.WithStops(&switches{disabled: map[string]stop.Stop{"keyed": {}}}))
			client := asker{built: built, query: tc.query, token: benToken, older: tc.older}

			status, answer := client.ask(t, rpc.MethodToolsList, "")
			if status != http.StatusOK {
				t.Fatalf("status %d, body %s", status, answer)
			}

			if got := strings.Join(listed(t, answer), " "); got != tc.want {
				t.Errorf("got  %s\nwant %s", got, tc.want)
			}

			if strings.Contains(string(answer), `"outputSchema"`) != tc.wantSchema {
				t.Errorf("the search tool and nothing else says what it returns: %s", answer)
			}

			if strings.Contains(string(answer), "ttlMs") == tc.older {
				t.Errorf("only the modern revision has a lifetime: %s", answer)
			}

			if _, again := client.ask(t, rpc.MethodToolsList, ""); string(again) != string(answer) {
				t.Errorf("the list differs between two requests")
			}
		})
	}
}

// The model is told how the two tools work when the client connects, and
// only in the mode.
func TestTheSearchModeExplainsItself(t *testing.T) {
	t.Parallel()

	const start = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{}}}`

	cases := []struct {
		name, query string
		older       bool
		want        bool
	}{
		{name: "to a modern client", query: searchMode, want: true},
		{name: "to a client with a session", query: searchMode, older: true, want: true},
		{name: "not at the plain address", want: false},
		{name: "nor there to a client with a session", older: true, want: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			built := newStack(t)
			header, body := modernHeader(rpc.MethodDiscover), modernBody(rpc.MethodDiscover, "")

			if tc.older {
				header, body = nil, start
			}

			status, _, answer := built.sendAll(t, tc.query, evaToken, header, body)
			if status != http.StatusOK || !strings.Contains(string(answer), `"name":"aigw"`) {
				t.Fatalf("status %d, body %s", status, answer)
			}

			if strings.Contains(string(answer), "Call `search_tools` first") != tc.want {
				t.Errorf("instructions for the search mode: %t, in %s", !tc.want, answer)
			}
		})
	}
}

// found returns the names in the answer of `search_tools`, from its text
// and from its structured content, which must agree.
func found(t *testing.T, body []byte) []string {
	t.Helper()

	type tools struct {
		Tools []struct {
			Name   string          `json:"name"`
			Schema json.RawMessage `json:"inputSchema"`
		} `json:"tools"`
	}

	var result struct {
		Structured tools `json:"structuredContent"`
		IsError    bool  `json:"isError"`
	}

	if decodeErr := json.Unmarshal(rpc.Last(body).Result, &result); decodeErr != nil || result.IsError || result.Structured.Tools == nil {
		t.Fatalf("no search result in %s", body)
	}

	names := make([]string, 0, len(result.Structured.Tools))

	for _, tool := range result.Structured.Tools {
		if !strings.HasPrefix(string(tool.Schema), "{") {
			t.Errorf("%s has no input schema: %s", tool.Name, body)
		}

		names = append(names, tool.Name)
	}

	var inText tools

	if text := textOf(t, body); len(names) > 0 && (json.Unmarshal([]byte(text), &inText) != nil || len(inText.Tools) != len(names)) {
		t.Errorf("the text isn't the structured content: %s", text)
	}

	return names
}

func TestASearchForTools(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name, token, arguments string
		older                  bool
		want                   string
		wantText               string
	}{
		{
			// A word in the name counts most, and `text` is in the
			// description and the parameters of the servers' own echo, not
			// in the approved one. Equal scores are in the order of names.
			name: "the best first", token: evaToken, arguments: `{"query":"echo text"}`,
			want: "keyed_echo legacy_echo modern_echo older_echo private_echo pinned-l_echo pinned_echo",
		},
		{name: "as many as asked for", token: evaToken, arguments: `{"query":"echo text","limit":2}`, want: "keyed_echo legacy_echo"},
		{name: "a limit as a string", token: evaToken, arguments: `{"query":"echo text","limit":"1"}`, want: "keyed_echo"},
		{
			// A server's name is in fewer tools than the word of the
			// description, and in their names, so it counts for more.
			name: "by the name of a server", token: evaToken, arguments: `{"query":"legacy credential"}`,
			want: "legacy_whoami legacy_echo legacy_slow keyed_whoami modern_whoami older_whoami private_whoami",
		},
		{name: "by a word of the description, in the plural and with capitals", token: evaToken, older: true, arguments: `{"query":"Credentials"}`, want: "keyed_whoami legacy_whoami modern_whoami older_whoami private_whoami"},
		{name: "by the start of a word", token: evaToken, arguments: `{"query":"sec"}`, want: "keyed_slow legacy_slow modern_slow older_slow private_slow"},
		{name: "no tool of a server of somebody else", token: benToken, arguments: `{"query":"credential private"}`, want: "keyed_whoami legacy_whoami modern_whoami older_whoami"},
		{name: "only what was approved of a server with approved tools", token: benToken, arguments: `{"query":"pinned"}`, want: "pinned-l_echo pinned_echo"},
		{name: "nothing", token: evaToken, arguments: `{"query":"zebra"}`, wantText: "No tool matches those words. Try other words"},
		{name: "nothing for the search tool itself", token: evaToken, arguments: `{"query":"search_tools"}`, wantText: "No tool matches those words."},
		{name: "a query without words", token: evaToken, arguments: `{"query":" "}`, wantText: "The search needs words to look for."},
		{name: "no arguments", token: evaToken, arguments: `{}`, wantText: "The search needs words to look for."},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			kept := &fakeCalls{}
			built := newStack(t, endpoint.WithTools(&fakeTools{}), endpoint.WithCalls(kept))
			client := asker{built: built, query: searchMode, token: tc.token, older: tc.older}

			status, answer := client.ask(t, rpc.MethodToolsCall, `"name":"search_tools","arguments":`+tc.arguments)
			if status != http.StatusOK || !strings.Contains(string(answer), `"id":7`) {
				t.Fatalf("status %d, body %s", status, answer)
			}

			if tc.wantText != "" {
				if got := textOf(t, answer); !strings.Contains(got, tc.wantText) {
					t.Errorf("got %q, want %q", got, tc.wantText)
				}
			} else if got := strings.Join(found(t, answer), " "); got != tc.want {
				t.Errorf("got  %s\nwant %s", got, tc.want)
			}

			if strings.Contains(string(answer), `"isError":true`) != strings.HasPrefix(tc.wantText, "The search needs") {
				t.Errorf("isError is wrong: %s", answer)
			}

			if _, again := client.ask(t, rpc.MethodToolsCall, `"name":"search_tools","arguments":`+tc.arguments); string(again) != string(answer) {
				t.Errorf("the same search gave two answers:\n%s\n%s", answer, again)
			}

			// A search calls no tool of a server.
			if len(kept.calls) != 0 {
				t.Errorf("a search left the record %+v", kept.calls)
			}
		})
	}
}

// A switched-off server has no tools to find.
func TestASearchLeavesOutAServerThatIsOff(t *testing.T) {
	t.Parallel()

	built := newStack(t, endpoint.WithStops(&switches{disabled: map[string]stop.Stop{"modern": {}, "older": {}}}))
	client := asker{built: built, query: searchMode, token: benToken}

	_, answer := client.ask(t, rpc.MethodToolsCall, `"name":"search_tools","arguments":{"query":"credential"}`)
	if got := strings.Join(found(t, answer), " "); got != "keyed_whoami legacy_whoami pinned-l_whoami pinned_whoami" {
		t.Errorf("got %s", got)
	}
}

func TestCallToolIsACallAtTheCombinedAddress(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name, token, arguments string
		older, rules           bool
		want                   string
		wantError              bool
		// record is the server, the tool and the decision in the record.
		record [3]string
	}{
		{name: "goes to the server in the name", token: evaToken, arguments: `{"name":"modern_echo","arguments":{"text":"hello"}}`, want: "hello", record: [3]string{"modern", "echo", state.CallAllowed}},
		{name: "from a client with a session, to an older server", token: evaToken, older: true, arguments: `{"name":"older_echo","arguments":{"text":"over a stream"}}`, want: "over a stream", record: [3]string{"older", "echo", state.CallAllowed}},
		{name: "with the server's credential", token: evaToken, arguments: `{"name":"legacy_whoami","arguments":{}}`, want: "Bearer shared", record: [3]string{"legacy", "whoami", state.CallAllowed}},
		{name: "without arguments", token: evaToken, arguments: `{"name":"keyed_whoami"}`, want: "k-1", record: [3]string{"keyed", "whoami", state.CallAllowed}},
		{name: "with arguments written as a string", token: evaToken, arguments: `{"name":"modern_echo","arguments":"{\"text\":\"from a string\"}"}`, want: "from a string", record: [3]string{"modern", "echo", state.CallAllowed}},
		{name: "a tool that isn't approved", token: evaToken, rules: true, arguments: `{"name":"modern_whoami","arguments":{}}`, want: "The tool whoami isn't approved.", wantError: true, record: [3]string{"modern", "whoami", state.CallDenied}},
		{name: "arguments with a secret", token: evaToken, rules: true, arguments: `{"name":"modern_echo","arguments":{"text":"my secret"}}`, want: "my [REDACTED]", record: [3]string{"modern", "echo", state.CallRedacted}},
		{name: "a server of somebody else", token: benToken, arguments: `{"name":"private_echo","arguments":{"text":"hello"}}`, want: "There is no tool of that name. Call `search_tools`", wantError: true, record: [3]string{"", "private_echo", state.CallDenied}},
		{name: "no name", token: evaToken, arguments: `{"arguments":{"text":"hello"}}`, want: "There is no tool of that name.", wantError: true, record: [3]string{"", "", state.CallDenied}},
		{name: "no arguments at all", token: evaToken, arguments: `"modern_echo"`, want: "There is no tool of that name.", wantError: true, record: [3]string{"", "", state.CallDenied}},
		{name: "itself", token: evaToken, arguments: `{"name":"call_tool","arguments":{"name":"modern_echo"}}`, want: "There is no tool of that name.", wantError: true, record: [3]string{"", "call_tool", state.CallDenied}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			kept := &fakeCalls{}
			options := []endpoint.Option{endpoint.WithCalls(kept)}

			if tc.rules {
				options = append(options, endpoint.WithTools(&fakeTools{}))
			}

			client := asker{built: newStack(t, options...), query: searchMode, token: tc.token, older: tc.older}

			status, answer := client.ask(t, rpc.MethodToolsCall, `"name":"call_tool","arguments":`+tc.arguments)
			if status != http.StatusOK || !strings.Contains(string(answer), tc.want) || !strings.Contains(string(answer), `"id":7`) {
				t.Fatalf("status %d, body %s, want %q", status, answer, tc.want)
			}

			if strings.Contains(string(answer), `"isError":true`) != tc.wantError {
				t.Errorf("isError is not %t: %s", tc.wantError, answer)
			}

			if len(kept.calls) != 1 {
				t.Fatalf("the record is %+v, want one call", kept.calls)
			}

			if got := [3]string{kept.calls[0].Server, kept.calls[0].Tool, kept.calls[0].Decision}; got != tc.record {
				t.Errorf("the record says %q, want %q", got, tc.record)
			}
		})
	}
}

// The same call gives the same answer and the same record with and
// without the mode: there is one way to a server, not two.
func TestCallToolAnswersLikeAPlainCall(t *testing.T) {
	t.Parallel()

	cases := []struct{ name, tool, arguments string }{
		{name: "an allowed call", tool: "modern_echo", arguments: `{"text":"hello"}`},
		{name: "a refused call", tool: "modern_whoami", arguments: `{}`},
		{name: "a redacted call", tool: "legacy_echo", arguments: `{"text":"a secret"}`},
		{name: "a tool the server doesn't have", tool: "pinned_echo_more", arguments: `{}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			plain, wrapped := &fakeCalls{}, &fakeCalls{}

			direct := asker{built: newStack(t, endpoint.WithTools(&fakeTools{}), endpoint.WithCalls(plain)), token: evaToken}
			through := asker{built: newStack(t, endpoint.WithTools(&fakeTools{}), endpoint.WithCalls(wrapped)), query: searchMode, token: evaToken}

			_, want := direct.ask(t, rpc.MethodToolsCall, `"name":"`+tc.tool+`","arguments":`+tc.arguments)
			_, got := through.ask(t, rpc.MethodToolsCall, `"name":"call_tool","arguments":{"name":"`+tc.tool+`","arguments":`+tc.arguments+`}`)

			if string(got) != string(want) {
				t.Errorf("got  %s\nwant %s", got, want)
			}

			if len(plain.calls) != 1 || len(wrapped.calls) != 1 {
				t.Fatalf("the records are %+v and %+v", plain.calls, wrapped.calls)
			}

			left, right := plain.calls[0], wrapped.calls[0]
			if left.Server != right.Server || left.Tool != right.Tool || left.Decision != right.Decision || left.Reason != right.Reason || left.ArgumentBytes != right.ArgumentBytes {
				t.Errorf("the records differ:\n%+v\n%+v", left, right)
			}
		})
	}
}

// The limit of calls per person counts a call through `call_tool`.
func TestCallToolCountsAgainstTheLimit(t *testing.T) {
	t.Parallel()

	limits := &limitOf{most: 1}
	client := asker{built: newStack(t, endpoint.WithLimits(limits)), query: searchMode, token: evaToken}
	call := `"name":"call_tool","arguments":{"name":"modern_echo","arguments":{"text":"hello"}}`

	if _, first := client.ask(t, rpc.MethodToolsCall, call); !strings.Contains(textOf(t, first), "hello") {
		t.Fatalf("the first call said %s", first)
	}

	// Searching is no call of a server's tool and counts against nothing.
	_, _ = client.ask(t, rpc.MethodToolsCall, `"name":"search_tools","arguments":{"query":"echo"}`)

	_, second := client.ask(t, rpc.MethodToolsCall, call)
	if !strings.Contains(textOf(t, second), "more than 1 times within a minute") || !strings.Contains(string(second), `"isError":true`) {
		t.Errorf("a call over the limit said %s", second)
	}

	if limits.calls["mock:eva modern"] != 2 || len(limits.calls) != 1 {
		t.Errorf("the limit counted %v, want two calls of modern and nothing else", limits.calls)
	}
}

func TestWhatTheSearchModeRefuses(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name, query, token, method string
		wantStatus                 int
		want                       string
	}{
		{name: "a mode it doesn't have", query: "?tools=serach", token: evaToken, method: rpc.MethodToolsList, wantStatus: http.StatusBadRequest, want: "Use `/mcp?tools=search`"},
		{name: "a mode without a value", query: "?tools", token: evaToken, method: rpc.MethodToolsList, wantStatus: http.StatusBadRequest, want: "names a mode"},
		{name: "nobody signed in, before anything about modes", query: "?tools=serach", method: rpc.MethodToolsList, wantStatus: http.StatusUnauthorized, want: "You are not signed in."},
		{name: "resources", query: searchMode, token: evaToken, method: "resources/list", wantStatus: http.StatusNotFound, want: "tools and nothing else"},
		{name: "a ping", query: searchMode, token: evaToken, method: rpc.MethodPing, wantStatus: http.StatusOK, want: `"result":{}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			built := newStack(t)

			status, _, answer := built.sendAll(t, tc.query, tc.token, modernHeader(tc.method), modernBody(tc.method, ""))
			if status != tc.wantStatus || !strings.Contains(string(answer), tc.want) {
				t.Fatalf("status %d, body %s, want %d and %q", status, answer, tc.wantStatus, tc.want)
			}
		})
	}
}

// A server's question in the middle of a call finds its way through
// `call_tool` like through a plain call: the client sends the same call
// again with its answer, to any replica.
func TestCallToolCarriesAServersQuestion(t *testing.T) {
	t.Parallel()

	cases := []struct{ name, tool, key string }{
		{name: "of an older server, which the gateway parks", tool: "legacy_ask", key: "input"},
		{name: "of a modern server", tool: "modern_ask", key: "name"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			built := newReplicas(t, 2, 10*time.Second)
			meta := `"_meta":{"` + rpc.MetaVersion + `":"` + rpc.Stateless + `","` + rpc.MetaCapabilities + `":` + forms + `}`

			call := func(at int, more string) rpc.Message {
				body := `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"call_tool","arguments":{"name":"` + tc.tool + `","arguments":{}}` + more + `,` + meta + `}}`

				request, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, built.gateways[at].URL+"/mcp"+searchMode, strings.NewReader(body))
				request.Header.Set("Authorization", "Bearer "+evaToken)
				request.Header.Set("Accept", "application/json, text/event-stream")
				request.Header.Set(rpc.HeaderVersion, rpc.Stateless)

				answer, sendErr := http.DefaultClient.Do(request)
				if sendErr != nil {
					t.Fatalf("sending: %v", sendErr)
				}

				defer func() { _ = answer.Body.Close() }()

				content, _ := io.ReadAll(answer.Body)

				return rpc.Last(content)
			}

			var asked struct {
				Type     string                     `json:"resultType"`
				Requests map[string]json.RawMessage `json:"inputRequests"`
				State    string                     `json:"requestState"`
			}

			first := call(0, "")
			if decodeErr := json.Unmarshal(first.Result, &asked); decodeErr != nil || asked.Type != "input_required" || asked.Requests[tc.key] == nil {
				t.Fatalf("the first answer asks for nothing: %s", first.Result)
			}

			state, _ := json.Marshal(asked.State)

			second := call(1, `,"inputResponses":{"`+tc.key+`":{"action":"accept","content":{"name":"eva"}}},"requestState":`+string(state))
			if !strings.Contains(string(second.Result), "hello eva") {
				t.Errorf("the second answer: %s", second.Result)
			}
		})
	}
}
