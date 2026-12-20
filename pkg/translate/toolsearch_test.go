package translate_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"

	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/translate"
)

// withSearch reads the recorded Codex request with tool search on, cut
// to its first items.
func withSearch(t *testing.T, items int) []byte {
	t.Helper()

	body, readErr := os.ReadFile(filepath.Join("testdata", "requests", "responses", "codex-tool-search.json"))
	if readErr != nil {
		t.Fatal(readErr)
	}

	input := gjson.GetBytes(body, "input").Array()
	if items > len(input) {
		t.Fatalf("the recording has %d items", len(input))
	}

	kept := make([]string, 0, items)
	for _, item := range input[:items] {
		kept = append(kept, item.Raw)
	}

	cut, setErr := sjson.SetRawBytes(body, "input", []byte("["+strings.Join(kept, ",")+"]"))
	if setErr != nil {
		t.Fatal(setErr)
	}

	return cut
}

// Codex with tool search on asks the model to look for tools, runs the
// search itself and adds what it found to the conversation. A model that
// is reached through another format gets the search as a function, its
// earlier calls as calls of that function, and the found tools as tools.
func TestToolSearchKeepsTheConversation(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		upstream protocol.Format
		history  string
		tools    string
	}{
		{name: "a Claude model", upstream: messages, history: "messages", tools: "tools.#.name"},
		{name: "a model with Chat Completions only", upstream: chat, history: "messages", tools: "tools.#.function.name"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			options := optionsFor(tc.upstream)
			options.Cache = false

			previous, names := "", ""

			// The recording ends with two searches: one that found two
			// tools, with a call of one of them, and one that found none.
			// Each cut is a request Codex sends: after the output of a tool,
			// or with the next message of the user.
			for _, items := range []int{11, 14, 16, 18, 20} {
				body := withSearch(t, items)

				converted, problem := translate.NewRequest(translate.Direction{Client: responses, Upstream: tc.upstream}, body, options)
				if problem != nil {
					t.Fatalf("with %d items: %v", items, problem)
				}

				again, _ := translate.NewRequest(translate.Direction{Client: responses, Upstream: tc.upstream}, body, options)
				if !bytes.Equal(converted.Body, again.Body) {
					t.Fatal("the same request gives other bytes the second time")
				}

				history := gjson.GetBytes(converted.Body, tc.history).Raw
				// The model's next call joins its last message, so the end of
				// that message doesn't count.
				if !strings.HasPrefix(history, strings.TrimRight(previous, "]}")) {
					t.Fatalf("item %d changed the earlier conversation\nbefore: %s\nafter:  %s", items, previous, history)
				}

				previous, names = history, gjson.GetBytes(converted.Body, tc.tools).Raw
			}

			for _, want := range []string{`"tool_search"`, `"calendar__list_events"`, `"calendar__create_event"`} {
				if strings.Count(names, want) != 1 {
					t.Errorf("the tools are %s, want %s once", names, want)
				}
			}

			for _, want := range []string{"call_search_1", "call_search_2", "calendar__list_events, calendar__create_event", "No tool was found."} {
				if !strings.Contains(previous, want) {
					t.Errorf("the conversation has no %q", want)
				}
			}
		})
	}
}

// The other model's call of the search function reaches Codex as the item
// it knows, so that it runs the search.
func TestToolSearchIsCalled(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		upstream protocol.Format
		body     string
		events   string
	}{
		{
			name: "by a Claude model", upstream: messages,
			body: `{"id":"msg_1","type":"message","role":"assistant","model":"m","stop_reason":"tool_use","usage":{"input_tokens":1,"output_tokens":1},` +
				`"content":[{"type":"tool_use","id":"toolu_1","name":"tool_search","input":{"query":"calendar"}}]}`,
			events: `event: message_start
data: {"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"m","content":[],"usage":{"input_tokens":1,"output_tokens":0}}}

event: content_block_start
data: {"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"toolu_1","name":"tool_search","input":{}}}

event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"query\":"}}

event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"\"calendar\"}"}}

event: content_block_stop
data: {"type":"content_block_stop","index":0}

event: message_delta
data: {"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":1}}

event: message_stop
data: {"type":"message_stop"}

`,
		},
		{
			name: "by a model with Chat Completions", upstream: chat,
			body: `{"id":"c_1","model":"m","usage":{},"choices":[{"index":0,"finish_reason":"tool_calls","message":{"role":"assistant","content":null,` +
				`"tool_calls":[{"id":"toolu_1","type":"function","function":{"name":"tool_search","arguments":"{\"query\":\"calendar\"}"}}]}}]}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			direction := translate.Direction{Client: responses, Upstream: tc.upstream}

			request, problem := translate.NewRequest(direction, withSearch(t, 14), optionsFor(tc.upstream))
			if problem != nil {
				t.Fatal(problem)
			}

			check := func(item gjson.Result, from string) {
				t.Helper()

				if item.Get("type").String() != "tool_search_call" || item.Get("execution").String() != "client" ||
					item.Get("call_id").String() != "toolu_1" || item.Get("arguments.query").String() != "calendar" || item.Get("status").String() != "completed" {
					t.Errorf("the %s has the item %s", from, item.Raw)
				}
			}

			response, responseErr := translate.NewResponse(direction, request.Response)
			if responseErr != nil {
				t.Fatal(responseErr)
			}

			whole, wholeErr := response.Whole([]byte(tc.body))
			if wholeErr != nil {
				t.Fatal(wholeErr)
			}

			check(gjson.GetBytes(whole, "output.0"), "answer")

			if tc.events == "" {
				return
			}

			streamed, streamErr := translate.NewResponse(direction, request.Response)
			if streamErr != nil {
				t.Fatal(streamErr)
			}

			var done []gjson.Result

			for line := range strings.SplitSeq(string(stream(streamed, []byte(tc.events), 7)), "\n") {
				event := gjson.Parse(strings.TrimPrefix(line, "data: "))
				if event.Get("type").String() == "response.output_item.done" {
					done = append(done, event.Get("item"))
				}

				if strings.Contains(event.Get("type").String(), "function_call_arguments") {
					t.Errorf("an event for a function call: %s", line)
				}
			}

			if len(done) != 1 {
				t.Fatalf("%d items were finished", len(done))
			}

			check(done[0], "stream")
		})
	}
}
