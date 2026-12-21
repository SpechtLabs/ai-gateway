package endpoint_test

import (
	"strings"
	"testing"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"

	"github.com/spechtlabs/ai-gateway/pkg/protocol"
)

// TestReasoningOfChatModels checks that a model behind Chat Completions gets
// its own reasoning back, whatever the client speaks. Without it the model
// forgets after every tool call what it was about to do, and some refuse the
// request. Another provider must not get it.
func TestReasoningOfChatModels(t *testing.T) {
	t.Parallel()

	const thought = "reasoning_content"

	cases := []struct {
		name, path, first string
		// items are where the answer has its content, and history where the
		// next request repeats it.
		items, history string
		// shown is where a person can read the reasoning.
		shown  string
		result func(call gjson.Result) string
	}{
		{
			name: "Codex", path: "/v1/responses", items: "output", history: "input.-1", shown: `output.#(type=="reasoning").summary.0.text`,
			first: `{"model":"m","reasoning":{"effort":"high","summary":"auto"},"include":["reasoning.encrypted_content"],"tools":[{"type":"function","name":"read","parameters":{"type":"object"}}],"input":[{"type":"message","role":"user","content":"Read it. [[tool:read {}]]"}]}`,
			result: func(output gjson.Result) string {
				return `{"type":"function_call_output","call_id":"` + output.Get(`#(type=="function_call").call_id`).String() + `","output":"ok"}`
			},
		},
		{
			name: "Claude Code", path: "/v1/messages", items: "content", history: "messages.1.content.-1", shown: `content.#(type=="thinking").thinking`,
			first: `{"model":"m","max_tokens":1000,"thinking":{"type":"adaptive"},"output_config":{"effort":"high"},"tools":[{"name":"read","input_schema":{"type":"object"}}],"messages":[{"role":"user","content":"Read it. [[tool:read {}]]"}]}`,
			result: func(content gjson.Result) string {
				return `{"role":"user","content":[{"type":"tool_result","tool_use_id":"` + content.Get(`#(type=="tool_use").id`).String() + `","content":"ok"}]}`
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			fleet, _ := searching(t, protocol.FormatChat, mocked(t, "a"))

			got := fleet.post(t.Context(), tc.path, tc.first)
			answer := gjson.Parse(got.Body.String())

			if got.Code != 200 || answer.Get(tc.shown).String() == "" || strings.Contains(got.Body.String(), "aigw.chat.v1:") {
				t.Fatalf("answer = %d %s, want readable reasoning with a sealed signature", got.Code, got.Body)
			}

			second := tc.first
			if tc.path == "/v1/messages" {
				second, _ = sjson.SetRaw(second, "messages.-1", `{"role":"assistant","content":[]}`)
			}

			for _, item := range answer.Get(tc.items).Array() {
				second, _ = sjson.SetRaw(second, tc.history, item.Raw)
			}

			list, _, _ := strings.Cut(tc.history, ".")
			second, _ = sjson.SetRaw(second, list+".-1", tc.result(answer.Get(tc.items)))

			if next := fleet.post(t.Context(), tc.path, second); next.Code != 200 {
				t.Fatalf("next answer = %d %s", next.Code, next.Body)
			}

			calls := fleet.a.Calls()
			message := gjson.GetBytes(calls[len(calls)-1].Body, `messages.#(role=="assistant")`)

			if message.Get(thought).String() != answer.Get(tc.shown).String() || !message.Get("tool_calls").Exists() {
				t.Errorf("message = %s, want the reasoning next to the call", message.Raw)
			}

			fleet.a.CallFunc = respond(503, "application/json", `{}`)

			if moved := fleet.post(t.Context(), tc.path, second); moved.Code != 200 {
				t.Fatalf("answer after the move = %d %s", moved.Code, moved.Body)
			}

			if calls := fleet.b.Calls(); len(calls) != 1 || strings.Contains(string(calls[0].Body), thought) || strings.Contains(string(calls[0].Body), "aigw.") {
				t.Errorf("%d calls after the move, want one without the reasoning", len(calls))
			}
		})
	}
}
