package chat

import (
	"strings"

	"github.com/spechtlabs/ai-gateway/pkg/translate/ir"
	"github.com/spechtlabs/ai-gateway/pkg/translate/wire"
)

const idPrefix = "chatcmpl-"

// paragraph separates texts that had something else between them, such as a
// tool call. The format has one text for the whole answer.
const paragraph = "\n\n"

// EncodeAnswer writes a complete answer for a Chat Completions client. The
// time is in seconds.
func EncodeAnswer(answer *ir.Answer, created int64) []byte {
	var (
		text     strings.Builder
		refusals []string
		calls    []*ir.Call
	)

	for index, block := range answer.Blocks {
		switch block.Kind {
		case ir.KindText:
			if text.Len() > 0 && answer.Blocks[index-1].Kind != ir.KindText {
				_, _ = text.WriteString(paragraph)
			}

			_, _ = text.WriteString(block.Text)
		case ir.KindRefusal:
			refusals = append(refusals, block.Text)
		case ir.KindCall:
			calls = append(calls, block.Call)
		case ir.KindReasoning, ir.KindSearch, ir.KindImage, ir.KindDocument, ir.KindResult:
			// The format has no field for reasoning.
		}
	}

	if answer.Ending.Stop == ir.StopRefusal && len(refusals) == 0 && answer.Ending.Explanation != "" {
		refusals = append(refusals, answer.Ending.Explanation)
	}

	writer := wire.NewWriter(1024)
	writer.Object()
	writer.Text("id", ir.AnswerID(idPrefix, answer.ID))
	writer.Text("object", "chat.completion")
	writer.Number("created", created)
	writer.Text("model", answer.Model)
	writer.Key("choices")
	writer.Array()
	writer.Object()
	writer.Number("index", 0)
	writer.Key("message")
	writer.Object()
	writer.Text("role", string(ir.RoleAssistant))
	writeOptional(writer, "content", text.String())
	writeOptional(writer, "refusal", strings.Join(refusals, ""))

	if len(calls) > 0 {
		writer.Key("tool_calls")
		writer.Array()

		for _, call := range calls {
			writer.Object()
			writer.Text("id", call.ID)
			writeCall(writer, *call, call.Input)
			writer.EndObject()
		}

		writer.EndArray()
	}

	writer.EndObject()
	writer.RawField("logprobs", "null")
	writer.Text("finish_reason", reasonOf(answer.Ending.Stop))
	writer.EndObject()
	writer.EndArray()
	writeUsage(writer, answer.Ending.Usage)
	writer.EndObject()

	return writer.Bytes()
}

func writeOptional(writer *wire.Writer, name, value string) {
	if value == "" {
		writer.RawField(name, "null")

		return
	}

	writer.Text(name, value)
}

// fieldsOf returns the type of a call and the field with its input.
func fieldsOf(call ir.Call) (kind, field string) {
	if call.Kind == ir.ToolCustom {
		return typeCustom, "input"
	}

	return typeFunction, "arguments"
}

func writeCall(writer *wire.Writer, call ir.Call, input string) {
	kind, field := fieldsOf(call)

	writer.Text("type", kind)
	writer.Key(kind)
	writer.Object()
	writer.Text("name", call.Name.Name)
	writer.Text(field, input)
	writer.EndObject()
}

func reasonOf(stop ir.Stop) string {
	switch stop {
	case ir.StopLimit, ir.StopContext:
		return "length"
	case ir.StopTool:
		return "tool_calls"
	case ir.StopRefusal:
		return "content_filter"
	case ir.StopEnd, ir.StopSequence, ir.StopPause:
	}

	return "stop"
}

func writeUsage(writer *wire.Writer, usage ir.Usage) {
	writer.Key("usage")
	writer.Object()
	writer.Number("prompt_tokens", usage.TotalInput())
	writer.Number("completion_tokens", usage.Output)
	writer.Number("total_tokens", usage.TotalInput()+usage.Output)
	writer.Key("prompt_tokens_details")
	writer.Object()
	writer.Number("cached_tokens", usage.CacheRead)
	writer.Number("cache_write_tokens", usage.CacheWrite)
	writer.EndObject()
	writer.Key("completion_tokens_details")
	writer.Object()
	writer.Number("reasoning_tokens", usage.Reasoning)
	writer.EndObject()
	writer.EndObject()
}
