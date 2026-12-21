package anthropic

import (
	"strings"

	"github.com/spechtlabs/ai-gateway/pkg/translate/ir"
	"github.com/spechtlabs/ai-gateway/pkg/translate/wire"
)

const idPrefix = "msg_"

// EncodeAnswer writes a complete answer for a Messages client.
func EncodeAnswer(answer *ir.Answer) []byte {
	writer := wire.NewWriter(1024)
	writer.Object()
	writeHead(writer, answer.ID, answer.Model)
	writer.Key("content")
	writer.Array()

	for _, block := range answer.Blocks {
		writeBlock(writer, block)
	}

	writer.EndArray()
	writeStop(writer, answer.Ending)
	writer.Key("usage")
	writeUsage(writer, answer.Ending.Usage)
	writer.EndObject()

	return writer.Bytes()
}

func writeHead(writer *wire.Writer, id, model string) {
	writer.Text("id", ir.AnswerID(idPrefix, id))
	writer.Text("type", "message")
	writer.Text("role", string(ir.RoleAssistant))
	writer.Text("model", model)
}

func writeBlock(writer *wire.Writer, block ir.Block) {
	writer.Object()

	switch block.Kind {
	case ir.KindCall:
		writeCall(writer, *block.Call, ir.FunctionInput(*block.Call))
	case ir.KindReasoning:
		writeReasoning(writer, *block.Reasoning)
	case ir.KindText, ir.KindRefusal, ir.KindImage, ir.KindDocument, ir.KindResult, ir.KindSearch:
		writer.Text("type", typeText)
		writer.Text("text", block.Text)
	}

	writer.EndObject()
}

func writeCall(writer *wire.Writer, call ir.Call, input string) {
	writer.Text("type", typeToolUse)
	writer.Text("id", call.ID)
	writer.Text("name", call.Name.Name)
	writer.RawField("input", input)
}

// writeReasoning writes readable reasoning as thinking. An OpenAI item goes
// into a block that clients keep and send back without looking at it.
func writeReasoning(writer *wire.Writer, reasoning ir.Reasoning) {
	if reasoning.Chat != "" {
		writer.Text("type", typeThinking)
		writer.Text("thinking", strings.Join(reasoning.Summary, "\n\n"))
		writer.Text("signature", ir.PackField(reasoning.Chat))

		return
	}

	writer.Text("type", typeRedactedThinking)
	writer.Text("data", ir.Pack(ir.OpenAIPrefix, reasoning.OpenAI))
}

func writeStop(writer *wire.Writer, ending ir.Ending) {
	reasons := map[ir.Stop]string{
		ir.StopEnd: "end_turn", ir.StopLimit: "max_tokens", ir.StopSequence: "stop_sequence", ir.StopTool: typeToolUse,
		ir.StopPause: "pause_turn", ir.StopRefusal: "refusal", ir.StopContext: "model_context_window_exceeded",
	}

	writer.Text("stop_reason", reasons[ending.Stop])

	if ending.Sequence != "" {
		writer.Text("stop_sequence", ending.Sequence)
	} else {
		writer.RawField("stop_sequence", "null")
	}

	if ending.Stop == ir.StopRefusal {
		writer.Key("stop_details")
		writer.Object()
		writer.Text("type", "refusal")
		writer.RawField("category", "null")

		if ending.Explanation != "" {
			writer.Text("explanation", ending.Explanation)
		} else {
			writer.RawField("explanation", "null")
		}

		writer.EndObject()
	}
}

func writeUsage(writer *wire.Writer, usage ir.Usage) {
	writer.Object()
	writer.Number("input_tokens", usage.Input)
	writer.Number("cache_creation_input_tokens", usage.CacheWrite)
	writer.Number("cache_read_input_tokens", usage.CacheRead)
	writer.Number("output_tokens", usage.Output)

	if usage.Reasoning > 0 {
		writer.Key("output_tokens_details")
		writer.Object()
		writer.Number("thinking_tokens", usage.Reasoning)
		writer.EndObject()
	}

	writer.EndObject()
}
