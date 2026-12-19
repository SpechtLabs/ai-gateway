package responses

import (
	"strings"

	"github.com/spechtlabs/ai-gateway/pkg/protocol/scan"

	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/translate/ir"
	"github.com/spechtlabs/ai-gateway/pkg/translate/openai"
)

// partsPerItem separates the keys of content parts from those of items.
const partsPerItem = 1 << 16

// StreamDecoder reads the events of a streamed answer of an OpenAI model.
type StreamDecoder struct {
	emit     func(ir.Event)
	origins  ir.Origins
	sequence *ir.Sequence
	calls    map[int]*call
	texts    map[int]*strings.Builder
	outcome  outcome
}

// NewStreamDecoder returns a decoder that passes events on to emit.
func NewStreamDecoder(origins ir.Origins, emit func(ir.Event)) *StreamDecoder {
	return &StreamDecoder{
		emit: emit, origins: origins, sequence: ir.NewSequence(emit),
		calls: map[int]*call{}, texts: map[int]*strings.Builder{},
	}
}

// call collects the input of a tool call.
type call struct {
	ir.Call

	received strings.Builder
}

func newCall(item gjson.Result, origins ir.Origins) *call {
	started := &call{Call: origins.Call(item.Get("call_id").String(), item.Get("name").String())}
	started.Kind = ir.ToolFunction

	if item.Get("type").String() == typeCustomCall {
		started.Kind = ir.ToolCustom
	}

	return started
}

// finish returns the input that the deltas left out, and the whole call.
func (call *call) finish(item gjson.Result) (string, ir.Call) {
	input := item.Get("arguments").String()
	if call.Kind == ir.ToolCustom {
		input = item.Get("input").String()
	}

	if input == "" {
		input = call.received.String()
	}

	if input == "" && call.Kind == ir.ToolFunction {
		input = "{}"
	}

	call.Input = input

	return strings.TrimPrefix(input, call.received.String()), call.Call
}

// Data takes the data of one server-sent event. Events that only repeat or
// announce something are left out.
func (decoder *StreamDecoder) Data(data []byte) {
	if !scan.Valid(data) {
		decoder.fail(ir.Failure{Kind: ir.FailureServer, Message: "The provider sent an event that is not valid JSON."})

		return
	}

	event := gjson.ParseBytes(data)
	item := int(event.Get("output_index").Int()) * partsPerItem
	part := item + int(event.Get("content_index").Int()) + 1

	switch event.Get("type").String() {
	case "response.created":
		response := event.Get("response")
		decoder.emit(ir.Event{Kind: ir.EventStart, ID: response.Get("id").String(), Model: response.Get("model").String()})
	case "response.output_item.added":
		decoder.itemAdded(item, event.Get("item"))
	case "response.output_item.done":
		decoder.itemDone(item, event.Get("item"))
	case "response.output_text.delta":
		decoder.text(part, ir.KindText, event.Get("delta").String())
	case "response.refusal.delta":
		decoder.text(part, ir.KindRefusal, event.Get("delta").String())
	case "response.content_part.done":
		decoder.partDone(part, event.Get("part"))
	case "response.function_call_arguments.delta", "response.custom_tool_call_input.delta":
		decoder.input(item, event.Get("delta").String())
	case "response.completed", "response.incomplete":
		decoder.emit(ir.Event{Kind: ir.EventFinish, Ending: decoder.outcome.ending(event.Get("response"))})
	case "response.failed":
		decoder.fail(openai.FailureOf(event.Get("response.error"), 0))
	case "error":
		decoder.fail(openai.DecodeError(data, 0))
	}
}

// End is called when the connection closes. The stream says itself when the
// answer is complete, so there is nothing to add.
func (decoder *StreamDecoder) End() {}

func (decoder *StreamDecoder) fail(failure ir.Failure) {
	decoder.emit(ir.Event{Kind: ir.EventFail, Failure: failure})
}

func (decoder *StreamDecoder) itemAdded(key int, item gjson.Result) {
	switch item.Get("type").String() {
	case typeMessage:
	case typeReasoning:
		// It only counts when it is complete, which can take minutes.
		decoder.emit(ir.Event{Kind: ir.EventPing})
	case typeFunctionCall, typeCustomCall:
		decoder.openCall(key, item)
	default:
		_, problem := blocksOf(item, decoder.origins)
		decoder.fail(ir.Failure{Kind: ir.FailureServer, Message: problem.Error()})
	}
}

func (decoder *StreamDecoder) openCall(key int, item gjson.Result) {
	started := newCall(item, decoder.origins)
	decoder.calls[key] = started
	opened := started.Call
	decoder.sequence.Send(key, ir.Event{Kind: ir.EventOpen, Block: ir.Block{Kind: ir.KindCall, Call: &opened}})
}

func (decoder *StreamDecoder) input(key int, piece string) {
	started, known := decoder.calls[key]
	if !known || piece == "" {
		return
	}

	started.received.WriteString(piece)
	decoder.sequence.Send(key, ir.Event{Kind: ir.EventDelta, Text: piece})
}

func (decoder *StreamDecoder) itemDone(key int, item gjson.Result) {
	switch item.Get("type").String() {
	case typeMessage:
		// Parts whose own events are missing.
		for index, part := range item.Get("content").Array() {
			decoder.partDone(key+index+1, part)
		}
	case typeFunctionCall, typeCustomCall:
		if decoder.calls[key] == nil {
			decoder.openCall(key, item)
		}

		rest, finished := decoder.calls[key].finish(item)
		delete(decoder.calls, key)

		if rest != "" {
			decoder.sequence.Send(key, ir.Event{Kind: ir.EventDelta, Text: rest})
		}

		decoder.close(key, ir.Block{Kind: ir.KindCall, Call: &finished})
	case typeReasoning:
		blocks, _ := blocksOf(item, decoder.origins)
		for _, block := range blocks {
			decoder.sequence.Send(key, ir.Event{Kind: ir.EventOpen, Block: ir.Block{Kind: block.Kind}})
			decoder.close(key, block)
		}
	}
}

func (decoder *StreamDecoder) close(key int, block ir.Block) {
	decoder.outcome.see(block)
	decoder.sequence.Send(key, ir.Event{Kind: ir.EventClose, Block: block})
}

func (decoder *StreamDecoder) text(key int, kind ir.Kind, piece string) {
	received, known := decoder.texts[key]
	if !known {
		received = &strings.Builder{}
		decoder.texts[key] = received
		decoder.sequence.Send(key, ir.Event{Kind: ir.EventOpen, Block: ir.Block{Kind: kind}})
	}

	if received != nil && piece != "" {
		received.WriteString(piece)
		decoder.sequence.Send(key, ir.Event{Kind: ir.EventDelta, Text: piece})
	}
}

// partDone closes a part. A part that is already closed has a nil builder,
// because the end of the item repeats it.
func (decoder *StreamDecoder) partDone(key int, part gjson.Result) {
	received, known := decoder.texts[key]
	if known && received == nil {
		return
	}

	block, problem := partOf(part)
	if problem != nil {
		decoder.fail(ir.Failure{Kind: ir.FailureServer, Message: problem.Error()})

		return
	}

	sent := ""
	if known {
		sent = received.String()
	}

	decoder.text(key, block.Kind, strings.TrimPrefix(block.Text, sent))
	decoder.texts[key] = nil
	decoder.close(key, block)
}
