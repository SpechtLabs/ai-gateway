package responses

import (
	"strings"
	"unicode/utf8"

	"github.com/spechtlabs/ai-gateway/pkg/translate/ir"
	"github.com/spechtlabs/ai-gateway/pkg/translate/wire"
)

// StreamEncoder writes the events of a streamed answer for a Responses
// client. Every event has a number, and every part is announced, sent in
// pieces and then repeated as a whole.
type StreamEncoder struct {
	head   head
	repeat bool

	output   []byte
	sequence int64
	finished [][]byte
	count    int
	refused  bool

	current *item
	text    strings.Builder
	summary strings.Builder
}

// NewStreamEncoder returns an encoder for one answer. The time is in
// seconds. With repeat the last event has all items again, as OpenAI sends
// it, which keeps the whole answer in memory.
func NewStreamEncoder(created int64, repeat bool) *StreamEncoder {
	return &StreamEncoder{head: head{created: created}, repeat: repeat}
}

// Take returns what was written since the last call.
func (encoder *StreamEncoder) Take() []byte {
	output := encoder.output
	encoder.output = nil

	return output
}

// Write takes the next event.
func (encoder *StreamEncoder) Write(event ir.Event) {
	switch event.Kind {
	case ir.EventStart:
		encoder.head.id, encoder.head.model = event.ID, event.Model
		encoder.response("response.created", statusInProgress, nil, nil)
		encoder.response("response.in_progress", statusInProgress, nil, nil)
	case ir.EventOpen:
		encoder.open(event.Block)
	case ir.EventDelta:
		encoder.delta(event.Text)
	case ir.EventClose:
		encoder.close(event.Block)
	case ir.EventPing:
		// A comment, which clients skip. Responses has no event for it.
		encoder.output = append(encoder.output, ": ping\n\n"...)
	case ir.EventFinish:
		encoder.finish(event.Ending)
	case ir.EventFail:
		encoder.response("response.failed", statusFailed, nil, &event.Failure)
	}
}

// event writes one server-sent event. Its name is repeated in the data.
func (encoder *StreamEncoder) event(name string, fields func(*wire.Writer)) {
	writer := wire.NewWriter(256)
	writer.Object()
	writer.Text("type", name)
	writer.Number("sequence_number", encoder.sequence)
	fields(writer)
	writer.EndObject()

	encoder.sequence++
	encoder.output = wire.Event(encoder.output, name, writer.Bytes())
}

func (encoder *StreamEncoder) response(name, status string, ending *settled, failure *ir.Failure) {
	encoder.event(name, func(writer *wire.Writer) {
		writer.Key("response")
		encoder.head.write(writer, status, encoder.finished, ending, failure)
	})
}

// add announces an item.
func (encoder *StreamEncoder) add(block ir.Block) {
	encoder.current = &item{id: itemID(encoder.head.id, block, encoder.count), status: statusInProgress, block: block}
	encoder.text.Reset()
	encoder.summary.Reset()
	encoder.item("response.output_item.added")
}

func (encoder *StreamEncoder) item(name string) {
	encoder.event(name, func(writer *wire.Writer) {
		writer.Number("output_index", int64(encoder.count))
		writer.Key("item")
		encoder.current.write(writer)
	})
}

// done repeats the item as a whole and ends it.
func (encoder *StreamEncoder) done(status string) {
	encoder.current.status = status
	encoder.item("response.output_item.done")

	if encoder.repeat {
		writer := wire.NewWriter(256)
		encoder.current.write(writer)
		encoder.finished = append(encoder.finished, writer.Bytes())
	}

	encoder.current = nil
	encoder.count++
}

// within writes an event about the current item.
func (encoder *StreamEncoder) within(name string, fields func(*wire.Writer)) {
	encoder.event(name, func(writer *wire.Writer) {
		writer.Text("item_id", encoder.current.id)
		writer.Number("output_index", int64(encoder.count))
		fields(writer)
	})
}

func (encoder *StreamEncoder) open(block ir.Block) {
	if encoder.current != nil {
		if block.Kind == ir.KindText && encoder.current.block.Kind == ir.KindText {
			// The next part of the same text, see itemsOf.
			return
		}

		encoder.endMessage(statusCompleted)
	}

	if block.Kind == ir.KindSearch || atOnce(block) {
		// These are only known at the end.
		return
	}

	encoder.add(block)

	if block.Kind != ir.KindText && block.Kind != ir.KindRefusal {
		return
	}

	encoder.refused = encoder.refused || block.Kind == ir.KindRefusal
	encoder.part("response.content_part.added")
}

// atOnce reports whether a call is an item that has no events for its
// parts: the local shell, and a search for tools.
func atOnce(block ir.Block) bool {
	return block.Call != nil && (block.Call.Kind == ir.ToolLocalShell || block.Call.Kind == ir.ToolSearch)
}

// part writes an event with the content part of a message as it is now.
func (encoder *StreamEncoder) part(name string) {
	encoder.within(name, func(writer *wire.Writer) {
		writer.Number("content_index", 0)
		writer.Key("part")
		encoder.current.writePart(writer)
	})
}

func (encoder *StreamEncoder) delta(text string) {
	if encoder.current == nil {
		return
	}

	switch encoder.current.block.Kind {
	case ir.KindText:
		encoder.text.WriteString(text)
		encoder.within("response.output_text.delta", func(writer *wire.Writer) {
			writer.Number("content_index", 0)
			writer.Text("delta", text)
			writer.RawField("logprobs", "[]")
		})
	case ir.KindRefusal:
		encoder.text.WriteString(text)
		encoder.within("response.refusal.delta", func(writer *wire.Writer) {
			writer.Number("content_index", 0)
			writer.Text("delta", text)
		})
	case ir.KindReasoning:
		encoder.summaryDelta(text)
	case ir.KindCall:
		name := "response.function_call_arguments.delta"
		if encoder.current.block.Call.Kind == ir.ToolCustom {
			name = "response.custom_tool_call_input.delta"
		}

		encoder.within(name, func(writer *wire.Writer) { writer.Text("delta", text) })
	case ir.KindImage, ir.KindDocument, ir.KindResult, ir.KindSearch:
	}
}

func (encoder *StreamEncoder) summaryDelta(text string) {
	if encoder.summary.Len() == 0 {
		encoder.summaryPart("response.reasoning_summary_part.added", "")
	}

	encoder.summary.WriteString(text)
	encoder.within("response.reasoning_summary_text.delta", func(writer *wire.Writer) {
		writer.Number("summary_index", 0)
		writer.Text("delta", text)
	})
}

func (encoder *StreamEncoder) summaryPart(name, text string) {
	encoder.within(name, func(writer *wire.Writer) {
		writer.Number("summary_index", 0)
		writer.Key("part")
		writeSummary(writer, text)
	})
}

func (encoder *StreamEncoder) close(block ir.Block) {
	switch block.Kind {
	case ir.KindText:
		// The message stays open, because the next block can continue it.
		before := utf8.RuneCountInString(encoder.text.String()) - utf8.RuneCountInString(block.Text)
		encoder.current.cited = append(encoder.current.cited, annotate(before, block)...)
	case ir.KindRefusal:
		encoder.endMessage(statusCompleted)
	case ir.KindReasoning:
		encoder.endReasoning(block)
	case ir.KindSearch:
		encoder.single(envelopeOf(encoder.head.id, block, encoder.count).block)
		encoder.single(block)
	case ir.KindCall:
		encoder.endCall(block)
	case ir.KindImage, ir.KindDocument, ir.KindResult:
	}
}

// single writes an item that has no events of its own.
func (encoder *StreamEncoder) single(block ir.Block) {
	encoder.add(block)
	encoder.done(statusCompleted)
}

func (encoder *StreamEncoder) endReasoning(block ir.Block) {
	if text := encoder.summary.String(); text != "" {
		encoder.within("response.reasoning_summary_text.done", func(writer *wire.Writer) {
			writer.Number("summary_index", 0)
			writer.Text("text", text)
		})
		encoder.summaryPart("response.reasoning_summary_part.done", text)
	}

	encoder.current.block = block
	encoder.done(statusCompleted)
}

func (encoder *StreamEncoder) endCall(block ir.Block) {
	if atOnce(block) {
		encoder.single(block)

		return
	}

	encoder.current.block = block

	if block.Call.Kind == ir.ToolCustom {
		encoder.within("response.custom_tool_call_input.done", func(writer *wire.Writer) { writer.Text("input", block.Call.Input) })
	} else {
		encoder.within("response.function_call_arguments.done", func(writer *wire.Writer) {
			writer.Text("name", block.Call.Name.Name)
			writer.Text("arguments", block.Call.Input)
		})
	}

	encoder.done(statusCompleted)
}

func (encoder *StreamEncoder) endMessage(status string) {
	if encoder.current == nil {
		return
	}

	text := encoder.text.String()
	encoder.current.block.Text = text

	if encoder.current.block.Kind == ir.KindRefusal {
		encoder.within("response.refusal.done", func(writer *wire.Writer) {
			writer.Number("content_index", 0)
			writer.Text("refusal", text)
		})
	} else {
		encoder.within("response.output_text.done", func(writer *wire.Writer) {
			writer.Number("content_index", 0)
			writer.Text("text", text)
			writer.RawField("logprobs", "[]")
		})
	}

	encoder.part("response.content_part.done")
	encoder.done(status)
}

func (encoder *StreamEncoder) finish(ending ir.Ending) {
	result := settle(ending, encoder.refused)

	if ending.Stop == ir.StopRefusal && !encoder.refused {
		refusal := refusalOf(ending)
		encoder.endMessage(statusIncomplete)
		encoder.Write(ir.Event{Kind: ir.EventOpen, Block: ir.Block{Kind: ir.KindRefusal}})
		encoder.Write(ir.Event{Kind: ir.EventDelta, Text: refusal.Text})
	}

	encoder.endMessage(result.status())
	encoder.response("response."+result.status(), result.status(), &result, nil)
}
