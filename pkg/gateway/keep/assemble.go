package keep

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/protocol"
)

// fields is a JSON object of a provider, whose fields the gateway doesn't
// all know: a new one has to stay in what is kept.
type fields map[string]any

// final returns the answer as one message. A body that is no stream is the
// message already. A stream is put together the way a client library does
// it, with its texts, its reasoning and its tool calls. A stream nobody can
// put together stays as it was.
func final(format protocol.Format, answer []byte) []byte {
	start := bytes.TrimLeft(answer, "\r\n ")
	if !bytes.HasPrefix(start, []byte("data:")) && !bytes.HasPrefix(start, []byte("event:")) && !bytes.HasPrefix(start, []byte(":")) {
		return answer
	}

	var events []gjson.Result

	for line := range strings.SplitSeq(string(answer), "\n") {
		data, isData := strings.CutPrefix(strings.TrimSpace(line), "data:")
		if data = strings.TrimSpace(data); isData && gjson.Valid(data) {
			events = append(events, gjson.Parse(data))
		}
	}

	var message []byte

	switch format {
	case protocol.FormatResponses:
		message = finalResponse(events)
	case protocol.FormatMessages:
		message = finalMessage(events)
	case protocol.FormatChat:
		message = finalChat(events)
	default:
	}

	if message == nil {
		return answer
	}

	return message
}

// encoded returns a value as JSON, or nil.
func encoded(value fields) []byte {
	text, encodeErr := json.Marshal(value)
	if encodeErr != nil {
		return nil
	}

	return text
}

// finalResponse returns the response of the Responses API, which the last
// event of its stream carries whole.
func finalResponse(events []gjson.Result) []byte {
	for _, event := range slices.Backward(events) {
		if response := event.Get("response"); response.IsObject() && strings.HasPrefix(event.Get("type").String(), "response.") {
			return []byte(response.Raw)
		}
	}

	return nil
}

// message is a message of the Messages API while its stream is read.
type message struct {
	head   fields
	blocks []fields
	// inputs are the arguments of tool calls, which arrive as pieces of
	// JSON text, by the place of their block.
	inputs map[int]*strings.Builder
}

// finalMessage puts a stream of the Messages API together.
// https://platform.claude.com/docs/en/build-with-claude/streaming
func finalMessage(events []gjson.Result) []byte {
	built := &message{inputs: map[int]*strings.Builder{}}

	for _, event := range events {
		built.add(event)
	}

	if built.head == nil {
		return nil
	}

	for index, text := range built.inputs {
		var input any
		if json.Unmarshal([]byte(text.String()), &input) == nil {
			built.blocks[index]["input"] = input
		}
	}

	built.head["content"] = built.blocks

	return encoded(built.head)
}

// add reads one event.
func (message *message) add(event gjson.Result) {
	index := int(event.Get("index").Int())

	switch event.Get("type").String() {
	case "message_start":
		message.head, _ = event.Get("message").Value().(map[string]any)
	case "content_block_start":
		block, _ := event.Get("content_block").Value().(map[string]any)
		for len(message.blocks) <= index {
			message.blocks = append(message.blocks, fields{})
		}

		message.blocks[index] = block
	case "content_block_delta":
		if index < len(message.blocks) && message.blocks[index] != nil {
			message.delta(index, event.Get("delta"))
		}
	case "message_delta":
		if message.head != nil {
			message.end(event)
		}
	default:
	}
}

// delta adds a piece to a content block.
func (message *message) delta(index int, delta gjson.Result) {
	block := message.blocks[index]
	appendTo := func(field string) {
		before, _ := block[field].(string)
		block[field] = before + delta.Get(field).String()
	}

	switch delta.Get("type").String() {
	case "text_delta":
		appendTo("text")
	case "thinking_delta":
		appendTo("thinking")
	case "signature_delta":
		appendTo("signature")
	case "input_json_delta":
		if message.inputs[index] == nil {
			message.inputs[index] = &strings.Builder{}
		}

		_, _ = message.inputs[index].WriteString(delta.Get("partial_json").String())
	default:
	}
}

// end reads the event that says why the message stopped and what it cost.
func (message *message) end(event gjson.Result) {
	event.Get("delta").ForEach(func(name, value gjson.Result) bool {
		message.head[name.String()] = value.Value()

		return true
	})

	usage, _ := message.head["usage"].(map[string]any)
	if usage == nil {
		usage = map[string]any{}
	}

	event.Get("usage").ForEach(func(name, value gjson.Result) bool {
		usage[name.String()] = value.Value()

		return true
	})

	message.head["usage"] = usage
}

// call is a tool call of a Chat Completions stream.
type call struct {
	id, kind, name string
	arguments      strings.Builder
}

// completion is a chat completion while its stream is read. It keeps the
// first choice, which is the only one the gateway's clients ask for.
type completion struct {
	head               fields
	content, reasoning strings.Builder
	calls              []*call
	finish             any
	seen               bool
}

// finalChat puts a stream of the Chat Completions API together.
func finalChat(events []gjson.Result) []byte {
	built := &completion{head: fields{"object": "chat.completion"}}

	for _, event := range events {
		built.add(event)
	}

	if !built.seen {
		return nil
	}

	answer := fields{"role": "assistant", "content": built.content.String()}
	if built.reasoning.Len() > 0 {
		answer["reasoning_content"] = built.reasoning.String()
	}

	if len(built.calls) > 0 {
		list := make([]fields, 0, len(built.calls))
		for _, made := range built.calls {
			list = append(list, fields{"id": made.id, "type": made.kind, "function": fields{"name": made.name, "arguments": made.arguments.String()}})
		}

		answer["tool_calls"] = list
	}

	built.head["choices"] = []fields{{"index": 0, "message": answer, "finish_reason": built.finish}}

	return encoded(built.head)
}

// add reads one chunk.
func (completion *completion) add(event gjson.Result) {
	for _, field := range []string{"id", "model", "created", "usage"} {
		if value := event.Get(field); value.Exists() && value.Type != gjson.Null {
			completion.head[field] = value.Value()
		}
	}

	choice := event.Get("choices.0")
	if !choice.Exists() {
		return
	}

	completion.seen = true

	_, _ = completion.content.WriteString(choice.Get("delta.content").String())
	_, _ = completion.reasoning.WriteString(choice.Get("delta.reasoning_content").String())

	for _, piece := range choice.Get("delta.tool_calls").Array() {
		completion.addCall(piece)
	}

	if reason := choice.Get("finish_reason"); reason.Type == gjson.String {
		completion.finish = reason.String()
	}
}

// addCall adds a piece of a tool call, which names its place in the list.
func (completion *completion) addCall(piece gjson.Result) {
	index := int(piece.Get("index").Int())
	for len(completion.calls) <= index {
		completion.calls = append(completion.calls, &call{kind: "function"})
	}

	made := completion.calls[index]

	if id := piece.Get("id").String(); id != "" {
		made.id = id
	}

	if kind := piece.Get("type").String(); kind != "" {
		made.kind = kind
	}

	made.name += piece.Get("function.name").String()
	_, _ = made.arguments.WriteString(piece.Get("function.arguments").String())
}
