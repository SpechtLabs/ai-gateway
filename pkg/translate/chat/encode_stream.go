package chat

import (
	"github.com/spechtlabs/ai-gateway/pkg/translate/ir"
	"github.com/spechtlabs/ai-gateway/pkg/translate/openai"
	"github.com/spechtlabs/ai-gateway/pkg/translate/wire"
)

// StreamEncoder writes the chunks of a streamed answer for a Chat
// Completions client.
type StreamEncoder struct {
	id        string
	model     string
	created   int64
	withUsage bool

	output  []byte
	block   ir.Block
	calls   int64
	refused bool

	// written is set once there was a text.
	written bool
}

// NewStreamEncoder returns an encoder for one answer. The time is in
// seconds. The usage is only sent to clients that asked for it.
func NewStreamEncoder(created int64, withUsage bool) *StreamEncoder {
	return &StreamEncoder{created: created, withUsage: withUsage}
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
		encoder.id, encoder.model = event.ID, event.Model
		encoder.delta(func(writer *wire.Writer) {
			writer.Text("role", string(ir.RoleAssistant))
			writer.Text("content", "")
		})
	case ir.EventOpen:
		encoder.open(event.Block)
	case ir.EventDelta:
		encoder.add(event.Text)
	case ir.EventClose:
		if event.Block.Kind == ir.KindCall {
			encoder.calls++
		}
	case ir.EventPing:
		// A comment, which clients skip. The format has no event for it.
		encoder.output = append(encoder.output, ": ping\n\n"...)
	case ir.EventFinish:
		encoder.finish(event.Ending)
	case ir.EventFail:
		encoder.output = wire.Event(encoder.output, "", openai.EncodeError(event.Failure))
	}
}

// chunk writes one chunk. Without a choice it carries only the usage.
func (encoder *StreamEncoder) chunk(choice func(*wire.Writer), usage *ir.Usage) {
	writer := wire.NewWriter(256)
	writer.Object()
	writer.Text("id", ir.AnswerID(idPrefix, encoder.id))
	writer.Text("object", "chat.completion.chunk")
	writer.Number("created", encoder.created)
	writer.Text("model", encoder.model)
	writer.Key("choices")
	writer.Array()

	if choice != nil {
		writer.Object()
		writer.Number("index", 0)
		choice(writer)
		writer.EndObject()
	}

	writer.EndArray()

	if usage != nil {
		writeUsage(writer, *usage)
	} else if encoder.withUsage {
		writer.RawField("usage", "null")
	}

	writer.EndObject()

	encoder.output = wire.Event(encoder.output, "", writer.Bytes())
}

func (encoder *StreamEncoder) delta(fields func(*wire.Writer)) {
	encoder.chunk(func(writer *wire.Writer) {
		writer.Key("delta")
		writer.Object()
		fields(writer)
		writer.EndObject()
		writer.RawField("finish_reason", "null")
	}, nil)
}

func (encoder *StreamEncoder) open(block ir.Block) {
	between := encoder.block.Kind != ir.KindText
	encoder.block = block

	if block.Kind == ir.KindText {
		if encoder.written && between {
			encoder.add(paragraph)
		}

		encoder.written = true
	}

	encoder.refused = encoder.refused || block.Kind == ir.KindRefusal

	if block.Call != nil {
		encoder.call(block.Call.ID, *block.Call, "")
	}
}

func (encoder *StreamEncoder) add(text string) {
	switch encoder.block.Kind {
	case ir.KindText:
		encoder.delta(func(writer *wire.Writer) { writer.Text("content", text) })
	case ir.KindRefusal:
		encoder.delta(func(writer *wire.Writer) { writer.Text("refusal", text) })
	case ir.KindCall:
		encoder.call("", *encoder.block.Call, text)
	case ir.KindReasoning, ir.KindSearch, ir.KindImage, ir.KindDocument, ir.KindResult:
		// The format has no field for reasoning.
	}
}

// call writes a piece of a tool call. Only the first one has the ID, the
// type and the name.
func (encoder *StreamEncoder) call(id string, call ir.Call, input string) {
	encoder.delta(func(writer *wire.Writer) {
		writer.Key("tool_calls")
		writer.Array()
		writer.Object()
		writer.Number("index", encoder.calls)

		if id != "" {
			writer.Text("id", id)
			writeCall(writer, call, input)
		} else {
			writePiece(writer, call, input)
		}

		writer.EndObject()
		writer.EndArray()
	})
}

func writePiece(writer *wire.Writer, call ir.Call, input string) {
	kind, field := fieldsOf(call)

	writer.Key(kind)
	writer.Object()
	writer.Text(field, input)
	writer.EndObject()
}

func (encoder *StreamEncoder) finish(ending ir.Ending) {
	if ending.Stop == ir.StopRefusal && !encoder.refused && ending.Explanation != "" {
		encoder.delta(func(writer *wire.Writer) { writer.Text("refusal", ending.Explanation) })
	}

	encoder.chunk(func(writer *wire.Writer) {
		writer.RawField("delta", "{}")
		writer.Text("finish_reason", reasonOf(ending.Stop))
	}, nil)

	if encoder.withUsage {
		encoder.chunk(nil, &ending.Usage)
	}

	encoder.output = append(encoder.output, "data: [DONE]\n\n"...)
}
