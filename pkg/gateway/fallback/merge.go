package fallback

import (
	"bytes"
	"encoding/json"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// usage is what one attempt used.
type usage struct {
	input, output, cacheRead, cacheWrite int64
}

// read takes over the numbers that a usage object has.
func (spent *usage) read(found gjson.Result) {
	for name, target := range map[string]*int64{
		"input_tokens": &spent.input, "output_tokens": &spent.output,
		"cache_read_input_tokens": &spent.cacheRead, "cache_creation_input_tokens": &spent.cacheWrite,
	} {
		if value := found.Get(name); value.Exists() {
			*target = value.Int()
		}
	}
}

// iteration is one attempt in `usage.iterations` of the answer.
type iteration struct {
	Type       string `json:"type"`
	Model      string `json:"model"`
	Input      int64  `json:"input_tokens"`
	Output     int64  `json:"output_tokens"`
	CacheRead  int64  `json:"cache_read_input_tokens"`
	CacheWrite int64  `json:"cache_creation_input_tokens"`
}

// handover is the block that marks where one model took over from another.
type handover struct {
	Type    string  `json:"type"`
	From    named   `json:"from"`
	To      named   `json:"to"`
	Trigger trigger `json:"trigger"`
}

type named struct {
	Model string `json:"model"`
}

type trigger struct {
	Type     string  `json:"type"`
	Category *string `json:"category"`
}

func (spent usage) iteration(kind, model string) iteration {
	return iteration{Type: kind, Model: model, Input: spent.input, Output: spent.output, CacheRead: spent.cacheRead, CacheWrite: spent.cacheWrite}
}

// handovers returns one block for each model that declined before this
// attempt.
func (attempt *Attempt) handovers() []handover {
	blocks := make([]handover, 0, len(attempt.before))

	for index, refusal := range attempt.before {
		next := attempt.model
		if index+1 < len(attempt.before) {
			next = attempt.before[index+1].Model
		}

		block := handover{Type: "fallback", From: named{Model: refusal.Model}, To: named{Model: next}, Trigger: trigger{Type: typeRefusal}}
		if refusal.Category != "" {
			block.Trigger.Category = &refusal.Category
		}

		blocks = append(blocks, block)
	}

	return blocks
}

// iterations lists every attempt with what it used, the way Anthropic's
// API does after a fallback. Each attempt is billed at its own model's
// price, and the numbers at the top of `usage` stay those of this one.
func (attempt *Attempt) iterations(spent usage) []iteration {
	list := make([]iteration, 0, len(attempt.before)+1)
	for _, refusal := range attempt.before {
		list = append(list, refusal.spent.iteration("message", refusal.Model))
	}

	return append(list, spent.iteration("fallback_message", attempt.model))
}

// merged returns a whole answer with the handovers in front of its content
// and every attempt in its usage.
func (attempt *Attempt) merged(body []byte) []byte {
	if !gjson.ValidBytes(body) || !gjson.GetBytes(body, "content").IsArray() {
		return body
	}

	content := make([]json.RawMessage, 0, len(attempt.before)+1)
	for _, block := range attempt.handovers() {
		content = append(content, encode(block))
	}

	for _, block := range gjson.GetBytes(body, "content").Array() {
		content = append(content, json.RawMessage(block.Raw))
	}

	spent := usage{}
	spent.read(gjson.GetBytes(body, "usage"))

	// Setting a field of a valid JSON object can't fail.
	body, _ = sjson.SetRawBytes(body, "content", encode(content))
	body, _ = sjson.SetRawBytes(body, "usage.iterations", encode(attempt.iterations(spent)))

	return body
}

// encode never fails for the types of this package.
func encode(value any) []byte {
	raw, _ := json.Marshal(value) //nolint:errchkjson // Strings and numbers always encode.

	return raw
}

// rewrite sends a later model's stream to the client: the handovers come
// after the start of the message, the blocks after them move back by as
// many places, and the end names every attempt.
func (attempt *Attempt) rewrite(piece []byte) error {
	attempt.pending = append(attempt.pending, piece...)

	for {
		end := bytes.Index(attempt.pending, []byte(eventEnd))
		if end < 0 {
			return nil
		}

		event := attempt.pending[:end+len(eventEnd)]
		changed := attempt.changed(event)
		attempt.pending = attempt.pending[end+len(eventEnd):]

		if _, writeErr := attempt.out.Write(changed); writeErr != nil {
			return writeErr
		}
	}
}

// changed returns one event as the client gets it.
func (attempt *Attempt) changed(event []byte) []byte {
	data := dataOf(event)
	moved := len(attempt.before)

	switch kind := gjson.GetBytes(data, "type").String(); kind {
	case typeStart:
		attempt.spent.read(gjson.GetBytes(data, "message.usage"))

		changed := bytes.Clone(event)
		for index, block := range attempt.handovers() {
			changed = append(changed, sse(blockStart, encode(blockEvent{Type: blockStart, Index: index, Block: &block}))...)
			changed = append(changed, sse(blockStop, encode(blockEvent{Type: blockStop, Index: index}))...)
		}

		return changed
	case blockStart, "content_block_delta", blockStop:
		// Setting a field of a valid JSON object can't fail.
		shifted, _ := sjson.SetBytes(data, "index", gjson.GetBytes(data, "index").Int()+int64(moved))

		return sse(kind, shifted)
	case typeDelta:
		attempt.spent.read(gjson.GetBytes(data, "usage"))
		listed, _ := sjson.SetRawBytes(data, "usage.iterations", encode(attempt.iterations(attempt.spent)))

		return sse(kind, listed)
	default:
		return event
	}
}

const blockStop = "content_block_stop"

// blockEvent opens or closes a block of a stream.
type blockEvent struct {
	Type  string    `json:"type"`
	Index int       `json:"index"`
	Block *handover `json:"content_block,omitempty"`
}

// sse writes one event of a stream.
func sse(name string, data []byte) []byte {
	event := make([]byte, 0, len(name)+len(data)+16)
	event = append(event, "event: "...)
	event = append(event, name...)
	event = append(event, "\ndata: "...)
	event = append(event, data...)

	return append(event, eventEnd...)
}
