package translate_test

import (
	"strings"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/translate"
)

// calledOnce is a Messages conversation up to the result of one tool call.
// The result is appended by the tests.
const calledOnce = `{"model":"m","max_tokens":10,"tools":[{"name":"f","input_schema":{"type":"object"}}],"messages":[` +
	`{"role":"user","content":"Hi."},{"role":"assistant","content":[{"type":"tool_use","id":"toolu_1","name":"f","input":{}}]},` +
	`{"role":"user","content":[`

// TestFailedToolResults pins what a model of another provider reads when a
// tool of a Messages client failed. OpenAI's formats have no field for
// `is_error`, so the result has to say it in its text. Without that the
// model takes an error message for the tool's output.
func TestFailedToolResults(t *testing.T) {
	t.Parallel()

	const (
		failed = "The tool call failed."
		image  = `{"type":"image","source":{"type":"base64","media_type":"image/png","data":"AAAA"}}`
	)

	cases := []struct {
		name     string
		upstream protocol.Format
		result   string
		path     string
		want     string
	}{
		{
			name: "text for Responses", upstream: responses, path: "input.2.output", want: failed + "\nboom",
			result: `{"type":"tool_result","tool_use_id":"toolu_1","is_error":true,"content":"boom"}`,
		},
		{
			name: "nothing but the flag for Responses", upstream: responses, path: "input.2.output", want: failed,
			result: `{"type":"tool_result","tool_use_id":"toolu_1","is_error":true}`,
		},
		{
			name: "an image for Responses", upstream: responses, path: "input.2.output.0.text", want: failed,
			result: `{"type":"tool_result","tool_use_id":"toolu_1","is_error":true,"content":[{"type":"text","text":"boom"},` + image + `]}`,
		},
		{
			name: "a tool that worked for Responses", upstream: responses, path: "input.2.output", want: "done",
			result: `{"type":"tool_result","tool_use_id":"toolu_1","is_error":false,"content":"done"}`,
		},
		{
			name: "text for Chat", upstream: chat, path: "messages.2.content", want: failed + "\nboom",
			result: `{"type":"tool_result","tool_use_id":"toolu_1","is_error":true,"content":"boom"}`,
		},
		{
			name: "nothing but the flag for Chat", upstream: chat, path: "messages.2.content", want: failed,
			result: `{"type":"tool_result","tool_use_id":"toolu_1","is_error":true}`,
		},
		{
			name: "an image for Chat", upstream: chat, path: "messages.2.content",
			want:   failed + "\nboom\nThe files of this result are in the next user message.",
			result: `{"type":"tool_result","tool_use_id":"toolu_1","is_error":true,"content":[{"type":"text","text":"boom"},` + image + `]}`,
		},
		{
			name: "a tool that worked for Chat", upstream: chat, path: "messages.2.content", want: "done",
			result: `{"type":"tool_result","tool_use_id":"toolu_1","content":"done"}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			converted := convert(t, messages, tc.upstream, []byte(calledOnce+tc.result+`]}]}`))

			if got := gjson.GetBytes(converted.Body, tc.path).String(); got != tc.want {
				t.Errorf("%s is %q, want %q\n%s", tc.path, got, tc.want, converted.Body)
			}

			if len(converted.Dropped) > 0 {
				t.Errorf("dropped %q", converted.Dropped)
			}
		})
	}
}

// TestToolReferences pins the result of Claude Code's tool search, which
// consists of `tool_reference` blocks only. The other formats offer every
// tool from the start, so the model has to read which ones it may call now.
// An empty result would make it search again.
func TestToolReferences(t *testing.T) {
	t.Parallel()

	const (
		references = `{"type":"tool_reference","tool_name":"alpha"},{"type":"tool_reference","tool_name":"beta"}`
		available  = "The tool alpha is available.\nThe tool beta is available."
	)

	cases := []struct {
		name     string
		upstream protocol.Format
		content  string
		path     string
		want     string
	}{
		{name: "only references for Responses", upstream: responses, content: references, path: "input.2.output", want: available},
		{name: "only references for Chat", upstream: chat, content: references, path: "messages.2.content", want: available},
		{
			name: "text and references for Responses", upstream: responses, path: "input.2.output", want: "Found 2.\n" + available,
			content: `{"type":"text","text":"Found 2."},` + references,
		},
		{
			name: "text and references for Chat", upstream: chat, path: "messages.2.content", want: "Found 2.\n" + available,
			content: `{"type":"text","text":"Found 2."},` + references,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			result := `{"type":"tool_result","tool_use_id":"toolu_1","content":[` + tc.content + `]}`
			converted := convert(t, messages, tc.upstream, []byte(calledOnce+result+`]}]}`))

			if got := gjson.GetBytes(converted.Body, tc.path).String(); got != tc.want {
				t.Errorf("%s is %q, want %q\n%s", tc.path, got, tc.want, converted.Body)
			}

			if len(converted.Dropped) > 0 {
				t.Errorf("dropped %q", converted.Dropped)
			}
		})
	}
}

// stepsOf lists the calls and results of a converted conversation in their
// order, with the role of whatever else stands between them. What the model
// said next to its calls is left out, because Chat Completions has one text
// for a whole answer.
func stepsOf(format protocol.Format, body []byte) []string {
	var steps []string

	add := func(step string) {
		if len(steps) == 0 || steps[len(steps)-1] != step || strings.Contains(step, " ") {
			steps = append(steps, step)
		}
	}

	other := func(role string) {
		switch role {
		case "assistant":
		case "developer":
			add("system")
		default:
			add(role)
		}
	}

	switch format {
	case protocol.FormatMessages:
		for _, message := range gjson.GetBytes(body, "messages").Array() {
			for _, block := range message.Get("content").Array() {
				switch block.Get("type").String() {
				case "tool_use":
					add("call " + block.Get("id").String())
				case "tool_result":
					add("result " + block.Get("tool_use_id").String())
				default:
					other(message.Get("role").String())
				}
			}
		}
	case protocol.FormatResponses:
		for _, item := range gjson.GetBytes(body, "input").Array() {
			switch kind := item.Get("type").String(); {
			case strings.HasSuffix(kind, "_output"):
				add("result " + item.Get("call_id").String())
			case strings.HasSuffix(kind, "_call"):
				add("call " + item.Get("call_id").String())
			default:
				other(item.Get("role").String())
			}
		}
	case protocol.FormatChat, protocol.FormatSystemOne:
		for _, message := range gjson.GetBytes(body, "messages").Array() {
			if message.Get("role").String() == "tool" {
				add("result " + message.Get("tool_call_id").String())

				continue
			}

			other(message.Get("role").String())

			for _, call := range message.Get("tool_calls").Array() {
				add("call " + call.Get("id").String())
			}
		}
	}

	return steps
}

// checkAnswered fails if a result has no call before it, or if anything but
// a result follows a call that has none yet. Every provider refuses such a
// conversation.
func checkAnswered(t *testing.T, steps []string) {
	t.Helper()

	open := map[string]bool{}

	for _, step := range steps {
		kind, id, _ := strings.Cut(step, " ")

		switch {
		case kind == "call":
			open[id] = true
		case kind == "result" && !open[id]:
			t.Errorf("the result of %s has no call before it", id)
		case kind == "result":
			delete(open, id)
		case len(open) > 0:
			t.Errorf("%s follows calls without a result: %v", step, open)
		}
	}

	if len(open) > 0 {
		t.Errorf("calls without a result: %v", open)
	}
}

// TestParallelCalls replays conversations in which the model called several
// tools at once. The calls have to keep their order, because a model reads
// its own earlier turn, and every result has to follow its call before
// anything else is said. The results keep the order the client sent.
func TestParallelCalls(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		client protocol.Format
		body   string
		want   string
	}{
		{
			name: "Messages with results in another order", client: messages,
			want: "user, call a, call b, call c, result c, result a, result b, user",
			body: `{"model":"m","max_tokens":10,"messages":[{"role":"user","content":"Hi."},` +
				`{"role":"assistant","content":[{"type":"text","text":"Three at once."},{"type":"tool_use","id":"a","name":"f","input":{"n":1}},` +
				`{"type":"tool_use","id":"b","name":"g","input":{"n":2}},{"type":"tool_use","id":"c","name":"f","input":{"n":3}}]},` +
				`{"role":"user","content":[{"type":"tool_result","tool_use_id":"c","content":"3"},{"type":"tool_result","tool_use_id":"a","content":"1"},` +
				`{"type":"tool_result","tool_use_id":"b","content":"2"},{"type":"text","text":"Go on."}]}]}`,
		},
		{
			name: "Messages with two rounds", client: messages,
			want: "user, call a, call b, result a, result b, call c, call d, result d, result c",
			body: `{"model":"m","max_tokens":10,"messages":[{"role":"user","content":"Hi."},` +
				`{"role":"assistant","content":[{"type":"tool_use","id":"a","name":"f","input":{}},{"type":"tool_use","id":"b","name":"g","input":{}}]},` +
				`{"role":"user","content":[{"type":"tool_result","tool_use_id":"a","content":"1"},{"type":"tool_result","tool_use_id":"b","content":"2"}]},` +
				`{"role":"assistant","content":[{"type":"tool_use","id":"c","name":"g","input":{}},{"type":"tool_use","id":"d","name":"f","input":{}}]},` +
				`{"role":"user","content":[{"type":"tool_result","tool_use_id":"d","content":"4"},{"type":"tool_result","tool_use_id":"c","content":"3"}]}]}`,
		},
		{
			name: "Responses with text and a note between the items", client: responses,
			want: "user, call a, call b, call c, result c, result a, result b, system",
			body: `{"model":"m","input":[{"role":"user","content":"Hi."},` +
				`{"type":"function_call","call_id":"a","name":"f","arguments":"{\"n\":1}"},{"type":"custom_tool_call","call_id":"b","name":"g","input":"two"},` +
				`{"type":"message","role":"assistant","content":[{"type":"output_text","text":"One more."}]},` +
				`{"type":"function_call","call_id":"c","name":"f","arguments":"{\"n\":3}"},{"type":"function_call_output","call_id":"c","output":"3"},` +
				`{"type":"function_call_output","call_id":"a","output":"1"},{"type":"message","role":"developer","content":"Note."},` +
				`{"type":"custom_tool_call_output","call_id":"b","output":"2"}]}`,
		},
		{
			name: "Responses with one call after the other", client: responses,
			want: "user, call a, result a, call b, result b",
			body: `{"model":"m","input":[{"role":"user","content":"Hi."},` +
				`{"type":"function_call","call_id":"a","name":"f","arguments":"{}"},{"type":"function_call_output","call_id":"a","output":"1"},` +
				`{"type":"function_call","call_id":"b","name":"g","arguments":"{}"},{"type":"function_call_output","call_id":"b","output":"2"}]}`,
		},
		{
			name: "Chat with results in another order", client: chat,
			want: "user, call a, call b, call c, result c, result a, result b, user",
			body: `{"model":"m","messages":[{"role":"user","content":"Hi."},{"role":"assistant","content":null,"tool_calls":[` +
				`{"id":"a","type":"function","function":{"name":"f","arguments":"{\"n\":1}"}},{"id":"b","type":"function","function":{"name":"g","arguments":"{\"n\":2}"}},` +
				`{"id":"c","type":"function","function":{"name":"f","arguments":"{\"n\":3}"}}]},` +
				`{"role":"tool","tool_call_id":"c","content":"3"},{"role":"tool","tool_call_id":"a","content":"1"},{"role":"tool","tool_call_id":"b","content":"2"},` +
				`{"role":"user","content":"Go on."}]}`,
		},
	}

	for _, tc := range cases {
		for _, upstream := range formats() {
			if upstream == tc.client {
				continue
			}

			t.Run(tc.name+" to "+string(upstream), func(t *testing.T) {
				t.Parallel()

				converted := convert(t, tc.client, upstream, []byte(tc.body))
				steps := stepsOf(upstream, converted.Body)

				if got := strings.Join(steps, ", "); got != tc.want {
					t.Errorf("the order is %s, want %s\n%s", got, tc.want, converted.Body)
				}

				checkAnswered(t, steps)

				if len(converted.Dropped) > 0 {
					t.Errorf("dropped %q", converted.Dropped)
				}
			})
		}
	}
}

// answerEvents writes the stream of a Responses answer with the given items.
func answerEvents(items []string) []byte {
	var events strings.Builder

	write := func(data string) {
		_, _ = events.WriteString("event: " + gjson.Get(data, "type").String() + "\ndata: " + data + "\n\n")
	}

	write(`{"type":"response.created","response":{"id":"resp_1","model":"m","status":"in_progress","output":[]}}`)

	for index, item := range items {
		position := `"output_index":` + string(rune('0'+index))
		write(`{"type":"response.output_item.added",` + position + `,"item":` + item + `}`)
		write(`{"type":"response.output_item.done",` + position + `,"item":` + item + `}`)
	}

	write(`{"type":"response.completed","response":{"id":"resp_1","model":"m","status":"completed","usage":{"input_tokens":1,"output_tokens":1}}}`)

	return []byte(events.String())
}

// TestCallsEndWithToolCalls checks the finish reason a Chat Completions
// client reads when a Responses model called tools. Responses only says that
// the answer is complete. A client that reads `stop` ends its agent loop
// instead of running the tools.
func TestCallsEndWithToolCalls(t *testing.T) {
	t.Parallel()

	const (
		text   = `{"type":"message","id":"msg_1","role":"assistant","status":"completed","content":[{"type":"output_text","text":"Looking it up.","annotations":[]}]}`
		first  = `{"type":"function_call","id":"fc_1","call_id":"call_1","name":"get_weather","arguments":"{\"city\":\"Oslo\"}","status":"completed"}`
		second = `{"type":"function_call","id":"fc_2","call_id":"call_2","name":"get_weather","arguments":"{\"city\":\"Rome\"}","status":"completed"}`
		custom = `{"type":"custom_tool_call","id":"ctc_1","call_id":"call_3","name":"apply_patch","input":"patch","status":"completed"}`
	)

	cases := []struct {
		name  string
		items []string
		want  string
		calls int
	}{
		{name: "one call", items: []string{first}, want: "tool_calls", calls: 1},
		{name: "text before a call", items: []string{text, first}, want: "tool_calls", calls: 1},
		{name: "text after a call", items: []string{first, text}, want: "tool_calls", calls: 1},
		{name: "two calls", items: []string{first, second}, want: "tool_calls", calls: 2},
		{name: "a call with plain text as input", items: []string{custom}, want: "tool_calls", calls: 1},
		{name: "no call", items: []string{text}, want: "stop", calls: 0},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			body := `{"id":"resp_1","model":"m","status":"completed","usage":{"input_tokens":1,"output_tokens":1},"output":[` + strings.Join(tc.items, ",") + `]}`

			whole, wholeErr := newResponse(t, chat, responses).Whole([]byte(body))
			if wholeErr != nil {
				t.Fatal(wholeErr)
			}

			choice := gjson.GetBytes(whole, "choices.0")
			if got := choice.Get("finish_reason").String(); got != tc.want {
				t.Errorf("the whole answer ends with %q, want %q\n%s", got, tc.want, whole)
			}

			if got := len(choice.Get("message.tool_calls").Array()); got != tc.calls {
				t.Errorf("the whole answer has %d calls, want %d\n%s", got, tc.calls, whole)
			}

			streamed := stream(newResponse(t, chat, responses), answerEvents(tc.items), 64)

			var (
				reasons []string
				ids     []string
			)

			for _, current := range parseEvents(t, streamed) {
				delta := gjson.Get(current.data, "choices.0")
				if reason := delta.Get("finish_reason").String(); reason != "" {
					reasons = append(reasons, reason)
				}

				for _, call := range delta.Get("delta.tool_calls").Array() {
					if id := call.Get("id").String(); id != "" {
						ids = append(ids, id)
					}
				}
			}

			if got := strings.Join(reasons, " "); got != tc.want {
				t.Errorf("the stream ends with %q, want %q\n%s", got, tc.want, streamed)
			}

			if len(ids) != tc.calls {
				t.Errorf("the stream has the calls %q, want %d\n%s", ids, tc.calls, streamed)
			}
		})
	}
}

// TestCallsEndWithToolUse is the same for a Messages client, whose agent
// loop goes on only after `tool_use`.
func TestCallsEndWithToolUse(t *testing.T) {
	t.Parallel()

	const call = `{"type":"function_call","id":"fc_1","call_id":"call_1","name":"get_weather","arguments":"{}","status":"completed"}`

	cases := []struct {
		name     string
		upstream protocol.Format
		body     string
	}{
		{
			name: "from Responses", upstream: responses,
			body: `{"id":"resp_1","model":"m","status":"completed","usage":{},"output":[` + call + `]}`,
		},
		{
			name: "from Chat", upstream: chat,
			body: `{"id":"c_1","model":"m","usage":{},"choices":[{"index":0,"finish_reason":"tool_calls","message":{"role":"assistant","content":null,` +
				`"tool_calls":[{"id":"call_1","type":"function","function":{"name":"get_weather","arguments":"{}"}}]}}]}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			response, problem := translate.NewResponse(
				translate.Direction{Client: messages, Upstream: tc.upstream}, responseOptions(t, messages, tc.upstream))
			if problem != nil {
				t.Fatal(problem)
			}

			whole, wholeErr := response.Whole([]byte(tc.body))
			if wholeErr != nil {
				t.Fatal(wholeErr)
			}

			if got := gjson.GetBytes(whole, "stop_reason").String(); got != "tool_use" {
				t.Errorf("the answer ends with %q\n%s", got, whole)
			}
		})
	}
}
