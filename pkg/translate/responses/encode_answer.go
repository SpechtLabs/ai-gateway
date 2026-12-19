package responses

import (
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/spechtlabs/ai-gateway/pkg/translate/ir"
	"github.com/spechtlabs/ai-gateway/pkg/translate/openai"
	"github.com/spechtlabs/ai-gateway/pkg/translate/wire"
)

// head is what every version of a response object repeats.
type head struct {
	id      string
	model   string
	created int64
}

// EncodeAnswer writes a complete answer for a Responses client. The time is
// in seconds.
func EncodeAnswer(answer *ir.Answer, created int64) []byte {
	blocks := answer.Blocks
	declinedItself := hasRefusal(blocks)
	ending := settle(answer.Ending, declinedItself)

	if answer.Ending.Stop == ir.StopRefusal && !declinedItself {
		blocks = append(slices.Clone(blocks), refusalOf(answer.Ending))
	}

	items := itemsOf(answer.ID, blocks, ending)
	output := make([][]byte, 0, len(items))

	for _, entry := range items {
		writer := wire.NewWriter(len(entry.block.Text) + 256)
		entry.write(writer)
		output = append(output, writer.Bytes())
	}

	writer := wire.NewWriter(1024)
	head{id: answer.ID, model: answer.Model, created: created}.write(writer, ending.status(), output, &ending, nil)

	return writer.Bytes()
}

// itemsOf joins neighboring texts. Claude splits a text wherever a source
// begins, and clients would show every item as a paragraph of its own.
func itemsOf(id string, blocks []ir.Block, ending settled) []item {
	var items []item

	for index, block := range blocks {
		last := len(items) - 1
		if block.Kind == ir.KindText && index > 0 && blocks[index-1].Kind == ir.KindText {
			items[last].cited = append(items[last].cited, annotate(utf8.RuneCountInString(items[last].block.Text), block)...)
			items[last].block.Text += block.Text

			continue
		}

		if block.Kind == ir.KindSearch {
			items = append(items, envelopeOf(id, block, len(items)))
		}

		items = append(items, item{
			id: itemID(id, block, len(items)), status: statusCompleted, block: block, cited: annotate(0, block),
		})
	}

	if len(items) > 0 && ending.reason != "" {
		items[len(items)-1].status = statusIncomplete
	}

	return items
}

// envelopeOf returns the reasoning item that carries the blocks of a search.
// The item for the search itself only has what the client displays.
func envelopeOf(id string, search ir.Block, index int) item {
	envelope := ir.Block{Kind: ir.KindReasoning, Reasoning: &ir.Reasoning{Claude: search.Reasoning.Claude}}

	return item{id: itemID(id, envelope, index), status: statusCompleted, block: envelope}
}

// refusalOf makes a message of the reason why a filter stopped the answer.
func refusalOf(ending ir.Ending) ir.Block {
	text := ending.Explanation
	if strings.TrimSpace(text) == "" {
		text = declined
	}

	return ir.Block{Kind: ir.KindRefusal, Text: text}
}

func hasRefusal(blocks []ir.Block) bool {
	for _, block := range blocks {
		if block.Kind == ir.KindRefusal {
			return true
		}
	}

	return false
}

// settled is an ending in the terms of Responses.
type settled struct {
	ir.Ending

	// reason says why the answer is incomplete.
	reason string
}

// settle finds out whether an answer counts as incomplete. A model that
// declines in its own words has completed its answer, and a filter that
// stopped it has not.
func settle(ending ir.Ending, declinedItself bool) settled {
	result := settled{Ending: ending}

	switch ending.Stop {
	case ir.StopLimit, ir.StopContext:
		result.reason = "max_output_tokens"
	case ir.StopRefusal:
		if !declinedItself {
			result.reason = "content_filter"
		}
	case ir.StopEnd, ir.StopTool, ir.StopSequence, ir.StopPause:
	}

	return result
}

func (ending settled) status() string {
	if ending.reason != "" {
		return statusIncomplete
	}

	return statusCompleted
}

// write writes a response object. The ending and the failure can be nil.
func (head head) write(writer *wire.Writer, status string, output [][]byte, ending *settled, failure *ir.Failure) {
	writer.Object()
	writer.Text("id", ir.AnswerID("resp_", head.id))
	writer.Text("object", "response")
	writer.Number("created_at", head.created)
	writer.Text("status", status)
	writer.Text("model", head.model)

	if failure != nil {
		writer.Key("error")
		writer.Object()
		writer.Text("code", openai.Code(*failure))
		writer.Text("message", failure.Text())
		writer.EndObject()
	} else {
		writer.RawField("error", "null")
	}

	if ending != nil && ending.reason != "" {
		writer.Key("incomplete_details")
		writer.Object()
		writer.Text("reason", ending.reason)
		writer.EndObject()
	} else {
		writer.RawField("incomplete_details", "null")
	}

	writer.Key("output")
	writer.Array()

	for _, entry := range output {
		writer.Raw(string(entry))
	}

	writer.EndArray()

	// OpenAI repeats the request here. Its SDKs need the fields, and no known
	// client reads them, so they have the defaults.
	writer.RawField("instructions", "null")
	writer.RawField("metadata", "{}")
	writer.Flag("parallel_tool_calls", true)
	writer.RawField("temperature", "null")
	writer.Text("tool_choice", "auto")
	writer.RawField("tools", "[]")
	writer.RawField("top_p", "null")

	if ending == nil {
		writer.RawField("usage", "null")
		writer.EndObject()

		return
	}

	writeUsage(writer, ending.Usage)

	if ending.Stop == ir.StopPause {
		// Codex sends the next request at once when the turn hasn't ended.
		writer.Flag("end_turn", false)
	}

	writer.EndObject()
}

func writeUsage(writer *wire.Writer, usage ir.Usage) {
	writer.Key("usage")
	writer.Object()
	writer.Number("input_tokens", usage.TotalInput())
	writer.Key("input_tokens_details")
	writer.Object()
	writer.Number("cached_tokens", usage.CacheRead)
	writer.Number("cache_write_tokens", usage.CacheWrite)
	writer.EndObject()
	writer.Number("output_tokens", usage.Output)
	writer.Key("output_tokens_details")
	writer.Object()
	writer.Number("reasoning_tokens", usage.Reasoning)
	writer.EndObject()
	writer.Number("total_tokens", usage.TotalInput()+usage.Output)
	writer.EndObject()
}
