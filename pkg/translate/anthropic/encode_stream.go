package anthropic

import (
	"github.com/spechtlabs/ai-gateway/pkg/translate/ir"
	"github.com/spechtlabs/ai-gateway/pkg/translate/wire"
)

// StreamEncoder writes the events of a streamed answer for a Messages client.
type StreamEncoder struct {
	output []byte
	index  int64
	kind   ir.Kind

	// plain is set while the input of a custom tool arrives. Messages has no
	// plain text as input, so it becomes the one string of an object.
	plain bool

	// shown is set while the open block is readable reasoning.
	shown bool
}

// NewStreamEncoder returns an encoder for one answer.
func NewStreamEncoder() *StreamEncoder {
	return &StreamEncoder{}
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
		encoder.start(event)
	case ir.EventOpen:
		encoder.open(event.Block)
	case ir.EventDelta:
		encoder.delta(event.Text)
	case ir.EventClose:
		encoder.close(event.Block)
	case ir.EventPing:
		encoder.event("ping", func(*wire.Writer) {})
	case ir.EventFinish:
		encoder.finish(event.Ending)
	case ir.EventFail:
		encoder.output = wire.Event(encoder.output, "error", EncodeError(event.Failure))
	}
}

// event writes one server-sent event. Its name is repeated in the data.
func (encoder *StreamEncoder) event(name string, fields func(*wire.Writer)) {
	writer := wire.NewWriter(256)
	writer.Object()
	writer.Text("type", name)
	fields(writer)
	writer.EndObject()

	encoder.output = wire.Event(encoder.output, name, writer.Bytes())
}

func (encoder *StreamEncoder) start(event ir.Event) {
	encoder.event("message_start", func(writer *wire.Writer) {
		writer.Key("message")
		writer.Object()
		writeHead(writer, event.ID, event.Model)
		writer.RawField("content", "[]")
		writer.RawField("stop_reason", "null")
		writer.RawField("stop_sequence", "null")
		writer.Key("usage")
		writeUsage(writer, event.Ending.Usage)
		writer.EndObject()
	})
}

func (encoder *StreamEncoder) open(block ir.Block) {
	encoder.kind = block.Kind
	encoder.plain = block.Call != nil && block.Call.Kind == ir.ToolCustom

	encoder.shown = block.Kind == ir.KindReasoning && block.Reasoning != nil && block.Reasoning.Chat != ""

	if encoder.shown {
		encoder.startBlock(func(writer *wire.Writer) {
			writer.Text("type", typeThinking)
			writer.Text("thinking", "")
			writer.Text("signature", "")
		})
	}

	if block.Kind == ir.KindReasoning {
		// Encrypted data is complete only at the end of the block.
		return
	}

	encoder.startBlock(func(writer *wire.Writer) {
		if block.Call != nil {
			writeCall(writer, *block.Call, "{}")

			return
		}

		writer.Text("type", typeText)
		writer.Text("text", "")
	})

	if encoder.plain {
		encoder.piece(`{"` + ir.CustomField + `":"`)
	}
}

func (encoder *StreamEncoder) startBlock(fields func(*wire.Writer)) {
	encoder.event("content_block_start", func(writer *wire.Writer) {
		writer.Number("index", encoder.index)
		writer.Key("content_block")
		writer.Object()
		fields(writer)
		writer.EndObject()
	})
}

func (encoder *StreamEncoder) delta(text string) {
	switch {
	case encoder.kind == ir.KindReasoning && !encoder.shown:
	case encoder.plain:
		quoted := wire.Quote(text)
		encoder.piece(quoted[1 : len(quoted)-1])
	default:
		encoder.piece(text)
	}
}

func (encoder *StreamEncoder) piece(text string) {
	encoder.event("content_block_delta", func(writer *wire.Writer) {
		writer.Number("index", encoder.index)
		writer.Key("delta")
		writer.Object()

		switch encoder.kind {
		case ir.KindCall:
			writer.Text("type", "input_json_delta")
			writer.Text("partial_json", text)
		case ir.KindReasoning:
			writer.Text("type", "thinking_delta")
			writer.Text("thinking", text)
		case ir.KindText, ir.KindRefusal, ir.KindImage, ir.KindDocument, ir.KindResult, ir.KindSearch:
			writer.Text("type", "text_delta")
			writer.Text("text", text)
		}

		writer.EndObject()
	})
}

func (encoder *StreamEncoder) close(block ir.Block) {
	switch {
	case encoder.shown:
		encoder.event("content_block_delta", func(writer *wire.Writer) {
			writer.Number("index", encoder.index)
			writer.Key("delta")
			writer.Object()
			writer.Text("type", "signature_delta")
			writer.Text("signature", ir.PackField(block.Reasoning.Chat))
			writer.EndObject()
		})
	case block.Kind == ir.KindReasoning:
		encoder.startBlock(func(writer *wire.Writer) { writeReasoning(writer, *block.Reasoning) })
	}

	if encoder.plain {
		encoder.piece(`"}`)
	}

	encoder.event("content_block_stop", func(writer *wire.Writer) { writer.Number("index", encoder.index) })
	encoder.index++
}

func (encoder *StreamEncoder) finish(ending ir.Ending) {
	encoder.event("message_delta", func(writer *wire.Writer) {
		writer.Key("delta")
		writer.Object()
		writeStop(writer, ending)
		writer.EndObject()
		writer.Key("usage")
		writeUsage(writer, ending.Usage)
	})
	encoder.event("message_stop", func(*wire.Writer) {})
}
