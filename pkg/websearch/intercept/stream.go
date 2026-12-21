package intercept

import (
	"context"
	"errors"
	"io"
	"strconv"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/protocol/scan"
	"github.com/spechtlabs/ai-gateway/pkg/translate/wire"
)

// streamBuffer is the most that is read at once. Reads return earlier, as
// soon as the provider sent something.
const streamBuffer = 32 << 10

// stream passes the events of all calls on as one message.
func (loop *loop) stream(ctx context.Context) humane.Error {
	body, offset := loop.turn.First, 0

	for isFirst := true; ; isFirst = false {
		reader := &events{loop: loop, offset: offset, next: offset, isFirst: isFirst, round: round{usage: counts{}}}

		if readErr := loop.read(ctx, body, reader.event, &reader.output, reader.over); readErr != nil || !reader.stopped {
			return readErr
		}

		offset = reader.next
		results := loop.search(ctx, &reader.round)
		loop.total.add(reader.round.usage)

		var written []byte
		for _, result := range results {
			written = appendResult(written, offset, result)
			offset++
		}

		isLast := !loop.goesOn(&reader.round)
		if isLast {
			written = loop.appendEnd(written, reader)
		}

		if _, writeErr := loop.output.Write(written); writeErr != nil || isLast {
			return plain(writeErr)
		}

		following, callErr := loop.next(ctx, &reader.round)
		if callErr != nil {
			return callErr
		}

		body = following
	}
}

// plain keeps a nil error nil.
func plain(writeErr error) humane.Error {
	if writeErr == nil {
		return nil
	}

	return humane.Wrap(writeErr, "The answer is no longer being read.", "Nothing to do.")
}

// read hands the events of one call to handle, and passes on what that adds
// to the output, until it is over.
func (loop *loop) read(ctx context.Context, body io.ReadCloser, handle func(data []byte), output *[]byte, over func() bool) humane.Error {
	defer guard(ctx, body)()

	parser := wire.NewEvents(handle)
	buffer := make([]byte, streamBuffer)

	for {
		count, readErr := body.Read(buffer)
		isWhole := parser.Feed(buffer[:count])

		if len(*output) > 0 {
			if _, writeErr := loop.output.Write(*output); writeErr != nil {
				return plain(writeErr)
			}

			*output = (*output)[:0]
		}

		switch {
		case !isWhole:
			return humane.New("The upstream sent an event that is too large.", "Try again.")
		case over() || errors.Is(readErr, io.EOF):
			return nil
		case readErr != nil:
			return humane.Wrap(readErr, "The upstream's stream broke off.", "Check the provider's status page.")
		}
	}
}

// appendResult writes a result block. Anthropic sends it in one piece.
func appendResult(written []byte, index int, block string) []byte {
	start := `{"type":"content_block_start","index":` + strconv.Itoa(index) + `,"content_block":` + block + `}`
	stop := `{"type":"content_block_stop","index":` + strconv.Itoa(index) + `}`

	return wire.Event(wire.Event(written, "content_block_start", []byte(start)), "content_block_stop", []byte(stop))
}

// appendEnd writes the last two events. Without a search they stay as they
// are.
func (loop *loop) appendEnd(written []byte, last *events) []byte {
	delta := last.delta

	if !last.isFirst || len(last.round.searches) > 0 {
		event := gjson.Parse(delta)
		changes := []scan.Change{{Name: "usage", Raw: usageOf(event.Get("usage"), loop.total, loop.answer.Searches())}}

		if len(last.round.searches) > 0 && last.round.stop == stopToolUse && !last.round.clientTools {
			// No tool is left that the client could run.
			changes = append(changes, scan.Change{Name: "delta", Raw: edit(event.Get("delta"), scan.Text("stop_reason", stopEndTurn))})
		}

		delta = edit(event, changes...)
	}

	if delta != "" {
		written = wire.Event(written, "message_delta", []byte(delta))
	}

	return wire.Event(written, "message_stop", []byte(`{"type":"message_stop"}`))
}

// events reads the events of one call.
type events struct {
	loop  *loop
	round round

	// output is what the client gets next.
	output []byte

	// isFirst is set for the call whose start the client sees.
	isFirst bool

	// offset is the client's index of this call's first block, and next the
	// one after the last block.
	offset, next int

	// open is the block that is arriving.
	open *openBlock

	// delta is the message_delta, which waits for the searches.
	delta string

	// stopped is set by message_stop, failed by an error event.
	stopped, failed bool
}

// over reports whether nothing of interest follows.
func (events *events) over() bool { return events.stopped || events.failed }

func (events *events) event(data []byte) {
	if events.stopped || events.failed {
		return
	}

	event := gjson.ParseBytes(data)

	switch kind := event.Get("type").String(); kind {
	case "message_start":
		events.round.usage.take(event.Get("message.usage"))

		if events.isFirst {
			events.pass(kind, data)
		}
	case "content_block_start":
		events.start(event)
	case "content_block_delta":
		if events.open != nil {
			events.open.add(event.Get("delta"))
		}

		events.renumber(kind, event)
	case "content_block_stop":
		events.finish()
		events.renumber(kind, event)
	case "message_delta":
		events.delta = event.Raw
		events.round.stop = event.Get("delta.stop_reason").String()
		events.round.usage.take(event.Get("usage"))
	case "message_stop":
		events.stopped = true
	case "error":
		events.failed = true
		events.pass(kind, data)
	default:
		events.pass(kind, data)
	}
}

func (events *events) pass(kind string, data []byte) {
	events.output = wire.Event(events.output, kind, data)
}

// renumber passes an event about a block on with the client's index.
func (events *events) renumber(kind string, event gjson.Result) {
	index := event.Get("index")
	number := int(index.Int()) + events.offset
	events.next = max(events.next, number+1)

	if events.offset == 0 || !index.Exists() {
		events.pass(kind, []byte(event.Raw))

		return
	}

	events.pass(kind, []byte(event.Raw[:index.Index]+strconv.Itoa(number)+event.Raw[index.Index+len(index.Raw):]))
}

func (events *events) start(event gjson.Result) {
	block := event.Get("content_block")
	events.open = &openBlock{start: block, texts: map[string]*strings.Builder{}}

	if !isSearchCall(block) {
		events.round.clientTools = events.round.clientTools || block.Get("type").String() == typeToolUse
		events.renumber("content_block_start", event)

		return
	}

	events.open.isSearch = true

	// The input follows in deltas.
	opened := useBlock(block.Get("id").String(), "{}")
	events.renumber("content_block_start", gjson.Parse(
		`{"type":"content_block_start","index":`+strconv.FormatInt(event.Get("index").Int(), 10)+`,"content_block":`+opened+`}`))
}

// finish remembers a complete block in the client's form.
func (events *events) finish() {
	open := events.open
	if open == nil {
		return
	}

	events.open = nil

	if !open.isSearch {
		events.round.blocks = append(events.round.blocks, open.block())

		return
	}

	asked := search{id: open.start.Get("id").String(), input: open.input()}
	events.round.add(asked)
}

// add remembers a search.
func (round *round) add(asked search) {
	input := asked.input
	if !scan.Valid([]byte(input)) {
		input = "{}"
	}

	round.searches = append(round.searches, asked)
	round.blocks = append(round.blocks, useBlock(asked.id, input))
}

// isSearchCall reports whether a block is the model's call of our tool.
func isSearchCall(block gjson.Result) bool {
	return block.Get("type").String() == typeToolUse && block.Get("name").String() == toolName
}

// openBlock puts a block together from its events, as a client does.
type openBlock struct {
	start     gjson.Result
	isSearch  bool
	partial   strings.Builder
	citations []string

	// texts are the fields that grow, such as `text` or `signature`.
	texts map[string]*strings.Builder
}

func (block *openBlock) add(delta gjson.Result) {
	switch delta.Get("type").String() {
	case "input_json_delta":
		block.partial.WriteString(delta.Get("partial_json").String())
	case "citations_delta":
		block.citations = append(block.citations, delta.Get("citation").Raw)
	default:
		// text_delta, thinking_delta and signature_delta have one field
		// each, with the name it has in the block.
		delta.ForEach(func(key, value gjson.Result) bool {
			if name := key.String(); name != "type" && value.Type == gjson.String {
				if block.texts[name] == nil {
					block.texts[name] = &strings.Builder{}
				}

				_, _ = block.texts[name].WriteString(value.String())
			}

			return true
		})
	}
}

// input returns the input of a tool. Some providers send it at the start.
func (block *openBlock) input() string {
	if input := block.partial.String(); strings.TrimSpace(input) != "" {
		return input
	}

	if input := block.start.Get("input"); input.IsObject() {
		return input.Raw
	}

	return "{}"
}

func (block *openBlock) block() string {
	var changes []scan.Change

	if block.partial.Len() > 0 {
		if input := block.input(); scan.Valid([]byte(input)) {
			changes = append(changes, scan.Change{Name: "input", Raw: input})
		}
	}

	if len(block.citations) > 0 {
		changes = append(changes, scan.Change{Name: "citations", Raw: "[" + strings.Join(block.citations, ",") + "]"})
	}

	for name, text := range block.texts {
		changes = append(changes, scan.Text(name, block.start.Get(name).String()+text.String()))
	}

	return edit(block.start, changes...)
}
