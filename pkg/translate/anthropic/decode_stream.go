package anthropic

import (
	"strings"

	"github.com/spechtlabs/ai-gateway/pkg/protocol/scan"

	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/translate/ir"
	"github.com/spechtlabs/ai-gateway/pkg/translate/wire"
)

// StreamDecoder reads the events of a streamed answer of Claude.
type StreamDecoder struct {
	emit     func(ir.Event)
	origins  ir.Origins
	searches searches
	current  *part
	ending   ir.Ending
}

// part is the block that is arriving.
type part struct {
	start     gjson.Result
	text      strings.Builder
	signature strings.Builder
	citations []ir.Citation
	call      *ir.CallReader
}

// NewStreamDecoder returns a decoder that passes events on to emit.
func NewStreamDecoder(origins ir.Origins, emit func(ir.Event)) *StreamDecoder {
	return &StreamDecoder{emit: emit, origins: origins}
}

// Data takes the data of one server-sent event.
func (decoder *StreamDecoder) Data(data []byte) {
	if !scan.Valid(data) {
		decoder.fail(ir.Failure{Kind: ir.FailureServer, Message: "The provider sent an event that is not valid JSON."})

		return
	}

	event := gjson.ParseBytes(data)

	switch event.Get("type").String() {
	case "message_start":
		takeUsage(&decoder.ending.Usage, event.Get("message.usage"))
		decoder.emit(ir.Event{
			Kind: ir.EventStart, ID: event.Get("message.id").String(), Model: event.Get("message.model").String(),
			Ending: ir.Ending{Usage: decoder.ending.Usage},
		})
	case "content_block_start":
		decoder.open(event.Get("content_block"))
	case "content_block_delta":
		decoder.delta(event.Get("delta"))
	case "content_block_stop":
		decoder.stop()
	case "message_delta":
		usage := decoder.ending.Usage
		decoder.ending = endingOf(event.Get("delta"))
		decoder.ending.Usage = usage
		takeUsage(&decoder.ending.Usage, event.Get("usage"))
	case "message_stop":
		decoder.search(decoder.searches.flush())
		decoder.emit(ir.Event{Kind: ir.EventFinish, Ending: decoder.ending})
	case "ping":
		decoder.emit(ir.Event{Kind: ir.EventPing})
	case "error":
		decoder.fail(failureOf(event.Get("error"), 0))
	}
}

// End is called when the connection closes. Claude says itself when the
// answer is complete, so there is nothing to add.
func (decoder *StreamDecoder) End() {}

func (decoder *StreamDecoder) fail(failure ir.Failure) {
	decoder.emit(ir.Event{Kind: ir.EventFail, Failure: failure})
}

func (decoder *StreamDecoder) open(block gjson.Result) {
	// Claude ends a block before the next one. A block that was not ended
	// would leave the client with two open ones.
	decoder.stop()

	decoder.current = &part{start: block}

	kind := block.Get("type").String()
	if kind == typeSearchResult || (kind == typeServerToolUse && block.Get("name").String() == webSearch) {
		return
	}

	decoder.search(decoder.searches.flush())

	opened := ir.Block{}

	switch kind {
	case typeText:
		opened.Kind = ir.KindText
	case typeThinking, typeRedactedThinking:
		opened.Kind = ir.KindReasoning
	case typeToolUse:
		call := decoder.origins.Call(block.Get("id").String(), block.Get("name").String())
		decoder.current.call = ir.NewCallReader(call)
		opened.Kind, opened.Call = ir.KindCall, &call
	default:
		decoder.fail(ir.Failure{Kind: ir.FailureServer, Message: unsupportedAnswer(kind).Error()})

		return
	}

	decoder.emit(ir.Event{Kind: ir.EventOpen, Block: opened})
	decoder.add(block.Get("text").String() + block.Get("thinking").String())
}

// add passes text on and remembers it.
func (decoder *StreamDecoder) add(text string) {
	decoder.current.text.WriteString(text)
	decoder.send(text)
}

func (decoder *StreamDecoder) send(text string) {
	if text != "" {
		decoder.emit(ir.Event{Kind: ir.EventDelta, Text: text})
	}
}

func (decoder *StreamDecoder) delta(delta gjson.Result) {
	if decoder.current == nil {
		return
	}

	switch delta.Get("type").String() {
	case "text_delta":
		decoder.add(delta.Get("text").String())
	case "thinking_delta":
		decoder.add(delta.Get("thinking").String())
	case "signature_delta":
		decoder.current.signature.WriteString(delta.Get("signature").String())
	case "citations_delta":
		decoder.current.citations = append(decoder.current.citations, citationsOf(gjson.Parse("["+delta.Get("citation").Raw+"]"))...)
	case "input_json_delta":
		piece := delta.Get("partial_json").String()
		if decoder.current.call == nil {
			// The query of a web search, which only goes into the envelope.
			decoder.current.text.WriteString(piece)

			return
		}

		decoder.send(decoder.current.call.Write(piece))
	}
}

func (decoder *StreamDecoder) stop() {
	current := decoder.current
	if current == nil {
		return
	}

	decoder.current = nil

	var closed ir.Block

	switch current.start.Get("type").String() {
	case typeText:
		closed = ir.Block{Kind: ir.KindText, Text: current.text.String(), Citations: current.citations}
	case typeToolUse:
		rest, call := current.call.Finish()
		decoder.send(rest)

		closed = ir.Block{Kind: ir.KindCall, Call: &call}
	case typeThinking:
		signature := current.start.Get("signature").String() + current.signature.String()
		closed = reasoningOf(current.rebuild(map[string]string{
			"thinking": wire.Quote(current.text.String()), "signature": wire.Quote(signature),
		}))
	case typeRedactedThinking:
		closed = reasoningOf(current.start)
	case typeServerToolUse:
		input := current.text.String()
		if !scan.Valid([]byte(input)) || input == "" {
			input = "{}"
		}

		decoder.collect(current.rebuild(map[string]string{"input": input}))

		return
	default:
		decoder.collect(current.start)

		return
	}

	decoder.emit(ir.Event{Kind: ir.EventClose, Block: closed})
}

// collect keeps a block of a search until the search is complete.
func (decoder *StreamDecoder) collect(raw gjson.Result) {
	decoder.searches.take(raw)

	if block, complete := decoder.searches.complete(); complete {
		decoder.search([]ir.Block{block})
	}
}

func (decoder *StreamDecoder) search(blocks []ir.Block) {
	for _, block := range blocks {
		decoder.emit(ir.Event{Kind: ir.EventOpen, Block: ir.Block{Kind: ir.KindSearch}})
		decoder.emit(ir.Event{Kind: ir.EventClose, Block: block})
	}
}

// rebuild returns the block that the stream sent in pieces: the first event
// with the values that came later. Fields this package doesn't know stay.
func (part *part) rebuild(values map[string]string) gjson.Result {
	writer := wire.NewWriter(len(part.start.Raw) + part.text.Len() + part.signature.Len())
	writer.Object()

	part.start.ForEach(func(key, value gjson.Result) bool {
		raw, replaced := values[key.String()]
		if !replaced {
			raw = value.Raw
		}

		writer.RawField(key.String(), raw)
		delete(values, key.String())

		return true
	})

	for _, name := range []string{"thinking", "signature", "input"} {
		if raw, missing := values[name]; missing {
			writer.RawField(name, raw)
		}
	}

	writer.EndObject()

	return gjson.ParseBytes(writer.Bytes())
}
