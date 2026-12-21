package keep

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/protocol"
)

func events(lines ...string) string {
	var stream strings.Builder

	for _, line := range lines {
		_, _ = stream.WriteString("data: " + line + "\n\n")
	}

	return stream.String()
}

func TestFinal(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		format protocol.Format
		answer string
		// want maps a path in the final message to its value.
		want map[string]string
		// same is set when the answer has to stay as it was.
		same bool
	}{
		{name: "a plain answer stays", format: protocol.FormatMessages, answer: `{"id":"msg_1"}`, same: true},
		{name: "an error stays", format: protocol.FormatChat, answer: `{"error":{"message":"no"}}`, same: true},
		{name: "a stream nobody can put together stays", format: protocol.FormatMessages, answer: "data: [DONE]\n\n", same: true},
		{name: "a stream of an unknown format stays", format: protocol.Format("other"), answer: events(`{"type":"x"}`), same: true},
		{
			name: "messages with thinking and a tool call", format: protocol.FormatMessages,
			answer: "event: message_start\n" + events(
				`{"type":"message_start","message":{"id":"msg_1","role":"assistant","model":"m","content":[],"usage":{"input_tokens":7,"output_tokens":1}}}`,
				`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":"","signature":""}}`,
				`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"Look it "}}`,
				`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"up."}}`,
				`{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"sig"}}`,
				`{"type":"content_block_stop","index":0}`,
				`{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"toolu_1","name":"weather","input":{}}}`,
				`{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"city\":"}}`,
				`{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"\"Bern\"}"}}`,
				`{"type":"content_block_stop","index":1}`,
				`{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":31}}`,
				`{"type":"message_stop"}`),
			want: map[string]string{
				"id": "msg_1", "content.0.thinking": "Look it up.", "content.0.signature": "sig",
				"content.1.name": "weather", "content.1.input.city": "Bern", "stop_reason": "tool_use",
				"usage.input_tokens": "7", "usage.output_tokens": "31",
			},
		},
		{
			name: "chat with two tool calls", format: protocol.FormatChat,
			answer: events(
				`{"id":"chatcmpl-1","model":"m","choices":[{"index":0,"delta":{"role":"assistant","content":"On "}}]}`,
				`{"id":"chatcmpl-1","choices":[{"index":0,"delta":{"content":"it."}}]}`,
				`{"id":"chatcmpl-1","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"weather","arguments":"{\"city\""}}]}}]}`,
				`{"id":"chatcmpl-1","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":":\"Bern\"}"}},{"index":1,"id":"call_2","type":"function","function":{"name":"time","arguments":"{}"}}]}}]}`,
				`{"id":"chatcmpl-1","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`,
				`{"id":"chatcmpl-1","choices":[],"usage":{"prompt_tokens":9,"completion_tokens":12}}`) + "data: [DONE]\n\n",
			want: map[string]string{
				"id": "chatcmpl-1", "model": "m", "choices.0.message.content": "On it.", "choices.0.finish_reason": "tool_calls",
				"choices.0.message.tool_calls.0.id": "call_1", "choices.0.message.tool_calls.0.function.arguments": `{"city":"Bern"}`,
				"choices.0.message.tool_calls.1.function.name": "time", "usage.completion_tokens": "12",
			},
		},
		{
			name: "responses carries its final message itself", format: protocol.FormatResponses,
			answer: events(
				`{"type":"response.created","response":{"id":"resp_1","status":"in_progress","output":[]}}`,
				`{"type":"response.output_text.delta","delta":"Hi"}`,
				`{"type":"response.completed","response":{"id":"resp_1","status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"Hi"}]}]}}`),
			want: map[string]string{"id": "resp_1", "status": "completed", "output.0.content.0.text": "Hi"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got := string(final(tc.format, []byte(tc.answer)))

			if tc.same {
				if got != tc.answer {
					t.Errorf("final() = %q, want the answer as it was", got)
				}

				return
			}

			if !json.Valid([]byte(got)) {
				t.Fatalf("final() = %q, want JSON", got)
			}

			for path, want := range tc.want {
				if value := gjson.Get(got, path).String(); value != want {
					t.Errorf("%s = %q, want %q in %s", path, value, want, got)
				}
			}
		})
	}
}
