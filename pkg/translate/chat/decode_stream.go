package chat

import (
	"slices"
	"strings"

	"github.com/spechtlabs/ai-gateway/pkg/protocol/scan"

	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/translate/ir"
	"github.com/spechtlabs/ai-gateway/pkg/translate/openai"
)

// The keys of text parts. Tool calls have their index, which starts at 0.
const (
	textKey      = -1
	refusalKey   = -2
	reasoningKey = -3
)

// StreamDecoder reads the chunks of a streamed Chat Completions answer.
type StreamDecoder struct {
	emit     func(ir.Event)
	origins  ir.Origins
	sequence *ir.Sequence
	started  bool
	ended    bool
	texts    map[int]*strings.Builder
	calls    map[int]*ir.CallReader
	field    string
	outcome  outcome
	usage    ir.Usage
}

// NewStreamDecoder returns a decoder that passes events on to emit.
func NewStreamDecoder(origins ir.Origins, emit func(ir.Event)) *StreamDecoder {
	return &StreamDecoder{
		emit: emit, origins: origins, sequence: ir.NewSequence(emit),
		texts: map[int]*strings.Builder{}, calls: map[int]*ir.CallReader{},
	}
}

// Data takes the data of one server-sent event.
func (decoder *StreamDecoder) Data(data []byte) {
	if string(data) == "[DONE]" {
		decoder.End()

		return
	}

	if !scan.Valid(data) {
		decoder.fail(ir.Failure{Kind: ir.FailureServer, Message: "The provider sent an event that is not valid JSON."})

		return
	}

	chunk := gjson.ParseBytes(data)
	if chunk.Get("error").IsObject() {
		decoder.fail(openai.DecodeError(data, 0))

		return
	}

	if !decoder.started {
		decoder.started = true
		decoder.emit(ir.Event{Kind: ir.EventStart, ID: chunk.Get("id").String(), Model: chunk.Get("model").String()})
	}

	if usage := chunk.Get("usage"); usage.IsObject() {
		decoder.usage = usageOf(usage)
	}

	choice := chunk.Get("choices.0")
	decoder.delta(choice.Get("delta"))

	if reason := choice.Get("finish_reason").String(); reason != "" {
		decoder.outcome.reason = reason
		decoder.closeText()
		decoder.closeCalls()
	}
}

// End is called at the end of the stream. The usage comes after the finish
// reason, so this is the first moment when the answer is complete.
func (decoder *StreamDecoder) End() {
	if decoder.outcome.reason == "" || decoder.ended {
		return
	}

	decoder.ended = true
	decoder.emit(ir.Event{Kind: ir.EventFinish, Ending: decoder.outcome.ending(decoder.usage)})
}

func (decoder *StreamDecoder) fail(failure ir.Failure) {
	decoder.emit(ir.Event{Kind: ir.EventFail, Failure: failure})
}

func (decoder *StreamDecoder) delta(delta gjson.Result) {
	if field, piece := reasoningOf(delta); piece != "" {
		if decoder.texts[reasoningKey] == nil {
			decoder.field = field
		}

		decoder.text(reasoningKey, ir.KindReasoning, piece)
	}

	decoder.text(textKey, ir.KindText, delta.Get("content").String())

	if refusal := delta.Get("refusal").String(); refusal != "" {
		decoder.outcome.refusal += refusal
		decoder.text(refusalKey, ir.KindRefusal, refusal)
	}

	for _, entry := range delta.Get("tool_calls").Array() {
		decoder.call(int(entry.Get("index").Int()), entry)
	}
}

func (decoder *StreamDecoder) text(key int, kind ir.Kind, piece string) {
	if piece == "" {
		return
	}

	if decoder.texts[key] == nil {
		decoder.closeText()

		decoder.texts[key] = &strings.Builder{}

		opened := ir.Block{Kind: kind}
		if kind == ir.KindReasoning {
			opened.Reasoning = &ir.Reasoning{Chat: decoder.field}
		}

		decoder.sequence.Send(key, ir.Event{Kind: ir.EventOpen, Block: opened})
	}

	_, _ = decoder.texts[key].WriteString(piece)
	decoder.sequence.Send(key, ir.Event{Kind: ir.EventDelta, Text: piece})
}

func (decoder *StreamDecoder) closeText() {
	// Only one is open at a time, because each closes the one before.
	for key, received := range decoder.texts {
		closed := ir.Block{Kind: ir.KindText, Text: received.String()}

		switch key {
		case refusalKey:
			closed.Kind = ir.KindRefusal
		case reasoningKey:
			closed = reasoningBlock(decoder.field, received.String())
		}

		decoder.sequence.Send(key, ir.Event{Kind: ir.EventClose, Block: closed})
		delete(decoder.texts, key)
	}
}

func (decoder *StreamDecoder) call(key int, entry gjson.Result) {
	if key < 0 {
		return
	}

	if decoder.calls[key] == nil {
		decoder.closeText()

		call := decoder.origins.Call(entry.Get("id").String(), entry.Get("function.name").String())
		decoder.calls[key] = ir.NewCallReader(call)
		decoder.outcome.called = true
		decoder.sequence.Send(key, ir.Event{Kind: ir.EventOpen, Block: ir.Block{Kind: ir.KindCall, Call: &call}})
	}

	decoder.input(key, decoder.calls[key].Write(entry.Get("function.arguments").String()))
}

func (decoder *StreamDecoder) input(key int, piece string) {
	if piece != "" {
		decoder.sequence.Send(key, ir.Event{Kind: ir.EventDelta, Text: piece})
	}
}

// closeCalls ends all calls at once. The format doesn't say when a single one
// is complete.
func (decoder *StreamDecoder) closeCalls() {
	keys := make([]int, 0, len(decoder.calls))
	for key := range decoder.calls {
		keys = append(keys, key)
	}

	slices.Sort(keys)

	for _, key := range keys {
		rest, call := decoder.calls[key].Finish()
		decoder.input(key, rest)
		decoder.sequence.Send(key, ir.Event{Kind: ir.EventClose, Block: ir.Block{Kind: ir.KindCall, Call: &call}})
		delete(decoder.calls, key)
	}
}
