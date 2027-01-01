package translate_test

import (
	"strings"
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/translate"
	"github.com/spechtlabs/ai-gateway/pkg/translate/ir"
)

func TestReadRequest(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		format protocol.Format
		body   string
		system string
		last   string
		// turns is how many messages there are, and 1 if it isn't set. A
		// system message of Chat Completions stays one.
		turns int
		fails bool
	}{
		{name: "messages", format: protocol.FormatMessages, body: `{"model":"m","max_tokens":8,"system":"Be brief.","messages":[{"role":"user","content":"Hello"}]}`, system: "Be brief.", last: "Hello"},
		{name: "chat", format: protocol.FormatChat, body: `{"model":"m","messages":[{"role":"system","content":"Be brief."},{"role":"user","content":"Hello"}]}`, last: "Hello", turns: 2},
		{name: "responses", format: protocol.FormatResponses, body: `{"model":"m","instructions":"Be brief.","input":"Hello"}`, system: "Be brief.", last: "Hello"},
		{name: "no JSON", format: protocol.FormatMessages, body: `{"model":`, fails: true},
		{name: "a format nobody translates", format: protocol.FormatSystemOne, body: `{}`, fails: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			request, readErr := translate.ReadRequest(tc.format, []byte(tc.body))
			if (readErr != nil) != tc.fails {
				t.Fatalf("error = %v, want one: %t", readErr, tc.fails)
			}

			if tc.fails {
				return
			}

			if strings.Join(request.System, "|") != tc.system || len(request.Messages) != max(tc.turns, 1) || request.Messages[len(request.Messages)-1].Blocks[0].Text != tc.last {
				t.Errorf("request = %+v", request)
			}
		})
	}
}

func TestReadAnswer(t *testing.T) {
	t.Parallel()

	messages := "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_1\",\"model\":\"m\",\"usage\":{\"input_tokens\":3,\"output_tokens\":1}}}\n\n" +
		"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n" +
		"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"Hel\"}}\n\n" +
		"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"lo\"}}\n\n"
	closed := "event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\n" +
		"event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":2}}\n\n" +
		"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"

	cases := []struct {
		name   string
		format protocol.Format
		body   string
		id     string
		text   string
		stop   ir.Stop
		fails  bool
	}{
		{name: "a whole message", format: protocol.FormatMessages, body: `{"id":"msg_1","type":"message","role":"assistant","model":"m","content":[{"type":"text","text":"Hello"}],"stop_reason":"end_turn","usage":{"input_tokens":3,"output_tokens":2}}`, id: "msg_1", text: "Hello", stop: ir.StopEnd},
		{name: "a stream of Messages", format: protocol.FormatMessages, body: messages + closed, id: "msg_1", text: "Hello", stop: ir.StopEnd},
		{name: "a stream that broke off keeps its text and has no ending", format: protocol.FormatMessages, body: messages, id: "msg_1", text: "Hello"},
		{
			name: "a whole completion", format: protocol.FormatChat, id: "chatcmpl-1", text: "Hello", stop: ir.StopEnd,
			body: `{"id":"chatcmpl-1","object":"chat.completion","model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"Hello"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":2}}`,
		},
		{
			name: "a stream of Chat Completions", format: protocol.FormatChat, id: "chatcmpl-1", text: "Hello", stop: ir.StopEnd,
			body: "data: {\"id\":\"chatcmpl-1\",\"model\":\"m\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"Hel\"}}]}\n\n" +
				"data: {\"id\":\"chatcmpl-1\",\"model\":\"m\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"lo\"}}]}\n\n" +
				"data: {\"id\":\"chatcmpl-1\",\"model\":\"m\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n",
		},
		{name: "no JSON", format: protocol.FormatMessages, body: `{"id":`, fails: true},
		{name: "a format nobody translates", format: protocol.FormatSystemOne, body: "data: {}\n\n", fails: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			answer, readErr := translate.ReadAnswer(tc.format, []byte(tc.body))
			if (readErr != nil) != tc.fails {
				t.Fatalf("error = %v, want one: %t", readErr, tc.fails)
			}

			if tc.fails {
				return
			}

			var texts []string

			for _, block := range answer.Blocks {
				if block.Kind == ir.KindText {
					texts = append(texts, block.Text)
				}
			}

			if answer.ID != tc.id || strings.Join(texts, "|") != tc.text || answer.Ending.Stop != tc.stop {
				t.Errorf("answer = %+v, texts %q", answer, texts)
			}
		})
	}
}
