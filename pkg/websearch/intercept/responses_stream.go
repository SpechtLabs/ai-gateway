package intercept

import (
	"context"
	"strconv"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/protocol/scan"
	"github.com/spechtlabs/ai-gateway/pkg/translate/wire"
)

// responsesStream passes the events of all calls on as one response.
func (loop *loop) responsesStream(ctx context.Context) humane.Error {
	joined := &joined{}
	body := loop.turn.First

	for isFirst := true; ; isFirst = false {
		reader := &itemEvents{loop: loop, joined: joined, isFirst: isFirst, offset: joined.next, round: round{usage: counts{}}}

		if readErr := loop.read(ctx, body, reader.event, &reader.output, reader.over); readErr != nil || !reader.stopped {
			return readErr
		}

		if len(reader.round.searches) > 0 {
			reader.results(loop.lookup(ctx, &reader.round))
		}

		joined.items = append(joined.items, reader.round.blocks...)

		isLast := !loop.goesOn(&reader.round)
		if isLast {
			reader.end()
		}

		if _, writeErr := loop.output.Write(reader.output); writeErr != nil || isLast {
			return plain(writeErr)
		}

		loop.total.add(reader.round.usage)

		following, callErr := loop.nextResponse(ctx, &reader.round)
		if callErr != nil {
			return callErr
		}

		body = following
	}
}

// joined is the one response that the client sees.
type joined struct {
	// id is the ID of the first call's response.
	id string

	// sequence is the number of the next event.
	sequence int64

	// next is the index of the next item.
	next int

	// items are all finished ones.
	items []string

	// searched is set once anything differs from the first call's response.
	searched bool
}

// itemEvents reads the events of one call.
type itemEvents struct {
	loop   *loop
	joined *joined
	round  round

	// output is what the client gets next.
	output []byte

	// isFirst is set for the call whose start the client sees.
	isFirst bool

	// offset is the client's index of this call's first item.
	offset int

	// open is the item of the search that is arriving.
	open *openSearch

	// waiting are searches whose items aren't finished for the client: as
	// long as nothing follows, it shows that a search is running.
	waiting []waitingSearch

	// last is the event that ends the response, and waits for the searches.
	last gjson.Result

	// stopped is set by the end of the response, failed by an error.
	stopped, failed bool
}

// openSearch is an announced call of the search.
type openSearch struct {
	index int64
}

// waitingSearch is a search and the index of its item.
type waitingSearch struct {
	number int
	index  int64
}

// over reports whether nothing of interest follows.
func (events *itemEvents) over() bool { return events.stopped || events.failed }

func (events *itemEvents) event(data []byte) {
	if events.over() {
		return
	}

	event := gjson.ParseBytes(data)

	switch kind := event.Get("type").String(); kind {
	case "response.created", "response.in_progress", "response.queued":
		if events.isFirst {
			events.joined.id = event.Get("response.id").String()
			events.pass(kind, event)
		}
	case "response.output_item.added":
		if item := event.Get("item"); isSearchFunction(item) {
			events.announce(search{id: item.Get("call_id").String()}, event.Get("output_index").Int())

			return
		}

		events.flush()
		events.pass(kind, event)
	case "response.output_item.done":
		events.item(kind, event)
	case "response.completed", "response.incomplete":
		events.stopped, events.last = true, gjson.Parse(event.Raw)
		events.round.stop = stopOf(event.Get("response"))
		events.round.usage.take(event.Get("response.usage"))
	case "response.failed", "error":
		events.failed = true
		events.pass(kind, event)
	default:
		if events.open != nil && event.Get("output_index").Int() == events.open.index {
			return // The arguments, which the client gets as a query.
		}

		events.pass(kind, event)
	}
}

// announce tells the client that a search is coming.
func (events *itemEvents) announce(asked search, index int64) {
	events.open, events.joined.searched = &openSearch{index: index}, true
	events.write("response.output_item.added", index, "item", searchItem(asked, statusInProgress, nil))
	events.write("response.web_search_call.in_progress", index, "item_id", wire.Quote(ownItem+shortID(asked.id)))
}

// item handles a complete one.
func (events *itemEvents) item(kind string, event gjson.Result) {
	item, index := event.Get("item"), event.Get("output_index").Int()

	if !isSearchFunction(item) {
		events.flush()

		events.round.clientTools = events.round.clientTools || forClient(item)
		events.round.blocks = append(events.round.blocks, item.Raw)
		events.pass(kind, event)

		return
	}

	asked := search{id: item.Get("call_id").String(), input: item.Get("arguments").String()}

	if events.open == nil {
		events.announce(asked, index)
	}

	events.open = nil
	events.round.ask(asked)
	events.waiting = append(events.waiting, waitingSearch{number: len(events.round.searches) - 1, index: index})
	events.write("response.web_search_call.searching", index, "item_id", wire.Quote(ownItem+shortID(asked.id)))
}

// flush finishes the items of the searches before something else begins,
// because clients keep the items in the order in which they end.
func (events *itemEvents) flush() {
	for _, waiting := range events.waiting {
		place := events.round.places[waiting.number]
		events.write("response.web_search_call.completed", waiting.index, "item_id", wire.Quote(ownItem+shortID(events.round.searches[waiting.number].id)))
		events.write("response.output_item.done", waiting.index, "item", events.round.blocks[place])
	}

	events.waiting = nil
}

// results ends the searches of the round and adds what they found.
func (events *itemEvents) results(findings []finding) {
	loop := events.loop

	// What the client already has stays.
	for _, waiting := range events.waiting {
		events.round.blocks[events.round.places[waiting.number]] = loop.foundItem(events.round.searches[waiting.number], findings[waiting.number])
	}

	events.flush()

	found := roundItem(events.round.searches, findings)
	events.round.blocks = append(events.round.blocks, found)

	index := int64(events.joined.next - events.offset)
	events.write("response.output_item.added", index, "item", found)
	events.write("response.output_item.done", index, "item", found)
}

// end writes the last event. Without a search it stays as it is.
func (events *itemEvents) end() {
	kind := events.last.Get("type").String()

	if !events.joined.searched {
		events.pass(kind, events.last)

		return
	}

	// A translated answer doesn't repeat its items here, and then this one
	// doesn't either.
	response := events.last.Get("response")

	items := events.joined.items
	if len(response.Get("output").Array()) == 0 {
		items = nil
	}

	merged := edit(events.last, scan.Change{Name: "response", Raw: events.loop.mergeResponse(response, events.joined.id, items)})
	events.pass(kind, gjson.Parse(merged))
}

// write sends an event about one item with one more field.
func (events *itemEvents) write(kind string, index int64, name, value string) {
	at := events.offset + int(index)
	events.joined.next = max(events.joined.next, at+1)

	writer := wire.NewWriter(len(value) + 128)
	writer.Object()
	writer.Text("type", kind)
	writer.Number("sequence_number", events.joined.sequence)
	writer.Number("output_index", int64(at))
	writer.RawField(name, value)
	writer.EndObject()

	events.joined.sequence++
	events.output = wire.Event(events.output, kind, writer.Bytes())
}

// pass sends an event of the provider on, with the client's numbers in it.
func (events *itemEvents) pass(kind string, event gjson.Result) {
	raw := event.Raw
	index, sequence := event.Get("output_index"), event.Get("sequence_number")

	if index.Exists() {
		at := events.offset + int(index.Int())
		events.joined.next = max(events.joined.next, at+1)

		// The later number first, so that the other one stays where it is.
		if index.Index > sequence.Index {
			raw = events.number(raw, index, int64(at))
			raw = events.count(raw, sequence)
		} else {
			raw = events.count(raw, sequence)
			raw = events.number(raw, index, int64(at))
		}
	} else {
		raw = events.count(raw, sequence)
	}

	events.output = wire.Event(events.output, kind, []byte(raw))
}

// count gives an event its number in the sequence.
func (events *itemEvents) count(raw string, sequence gjson.Result) string {
	if !sequence.Exists() {
		return raw
	}

	raw = events.number(raw, sequence, events.joined.sequence)
	events.joined.sequence++

	return raw
}

// number replaces a number. Most stay as they are.
func (*itemEvents) number(raw string, before gjson.Result, after int64) string {
	if before.Int() == after {
		return raw
	}

	return raw[:before.Index] + strconv.FormatInt(after, 10) + raw[before.Index+len(before.Raw):]
}
