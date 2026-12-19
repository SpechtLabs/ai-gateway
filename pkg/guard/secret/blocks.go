package secret

import (
	"bytes"

	"github.com/tidwall/gjson"
)

// span is a part of a body.
type span struct {
	start, end int
}

// block is a string in a body, with its quotes.
type block struct {
	span

	// name is the field at the top of the body that contains the block.
	name span

	// index is the position in that field, if it is a list.
	index int

	// container is the object or array around the block.
	container int

	// key is the field of the object, with its quotes. It is empty in
	// arrays.
	key span
}

func (block block) field(body []byte) string {
	if block.name.end == 0 {
		return ""
	}

	return string(body[block.name.start+1 : block.name.end-1])
}

// container is an object or an array.
type container struct {
	parent int
	object bool

	// key is the field this container is the value of.
	key span

	// kind is the value of the field `type`.
	kind span
}

// reader goes through a body once and notes every string. It doesn't nest
// function calls, so a deeply nested body can't exhaust the stack, and it
// doesn't care whether the JSON is valid.
type reader struct {
	body       []byte
	blocks     []block
	containers []container
	current    int

	// key is the last field name. named is set between it and its value.
	key   span
	named bool

	// depth, name and index keep track of the place at the top.
	depth int
	name  span
	index int
}

// blocks returns the strings of a body that can hold secrets and that may
// be changed.
func blocks(body []byte) []block {
	reader := &reader{body: body, current: -1, blocks: make([]block, 0, 256), containers: make([]container, 0, 256)}

	for position := 0; position < len(body); position++ {
		switch body[position] {
		case '"':
			end := stringEnd(body, position)
			reader.text(span{start: position, end: end})
			position = end - 1
		case '{', '[':
			reader.open(body[position] == '{')
		case '}', ']':
			reader.close()
		case ',':
			if reader.depth == 2 {
				reader.index++
			}
		}
	}

	return reader.searchable()
}

// stringEnd returns the position behind the closing quote.
func stringEnd(body []byte, start int) int {
	for position := start + 1; ; {
		next := bytes.IndexByte(body[position:], '"')
		if next < 0 {
			return len(body)
		}

		position += next

		slashes := 0
		for body[position-1-slashes] == '\\' {
			slashes++
		}

		position++

		if slashes%2 == 0 {
			return position
		}
	}
}

func (reader *reader) open(object bool) {
	if reader.depth == 1 {
		reader.index = 0
	}

	opened := container{parent: reader.current, object: object}
	if reader.named {
		opened.key = reader.key
	}

	reader.containers = append(reader.containers, opened)
	reader.current = len(reader.containers) - 1
	reader.named = false
	reader.depth++
}

func (reader *reader) close() {
	reader.named = false

	if reader.current >= 0 {
		reader.current = reader.containers[reader.current].parent
		reader.depth--
	}
}

// text handles a string: a field name or a value.
func (reader *reader) text(text span) {
	inObject := reader.current >= 0 && reader.containers[reader.current].object

	if inObject && !reader.named {
		reader.key, reader.named = text, true

		if reader.depth == 1 {
			reader.name, reader.index = text, 0
		}

		// A field that has a number as its value isn't noticed here: the
		// next string would count as the value. Look ahead instead.
		reader.named = reader.hasStringOrContainer(text.end)

		return
	}

	found := block{span: text, name: reader.name, index: reader.index, container: reader.current}

	if inObject {
		found.key = reader.key
		reader.named = false

		if string(reader.body[reader.key.start:reader.key.end]) == `"type"` {
			reader.containers[reader.current].kind = text
		}
	}

	if text.end-text.start >= minimumLength+len(`""`) {
		reader.blocks = append(reader.blocks, found)
	}
}

// hasStringOrContainer reports whether a field's value is one of these.
func (reader *reader) hasStringOrContainer(position int) bool {
	for ; position < len(reader.body); position++ {
		switch reader.body[position] {
		case ' ', '\t', '\r', '\n', ':':
		case '"', '{', '[':
			return true
		default:
			return false
		}
	}

	return false
}

// searchable filters the blocks. Only now is the type of every object
// known, because `type` can be its last field.
func (reader *reader) searchable() []block {
	// A container comes after the one around it, so one pass is enough.
	untouchable := make([]bool, len(reader.containers))
	for index, container := range reader.containers {
		untouchable[index] = isUntouchable(reader.word(container.kind)) || (container.parent >= 0 && untouchable[container.parent])
	}

	kept := reader.blocks[:0]

	for _, found := range reader.blocks {
		if found.container >= 0 && (untouchable[found.container] || reader.isFile(found)) {
			continue
		}

		kept = append(kept, found)
	}

	return kept
}

// word returns a string without its quotes.
func (reader *reader) word(text span) string {
	if text.end-text.start < len(`""`) {
		return ""
	}

	return string(reader.body[text.start+1 : text.end-1])
}

// isUntouchable reports whether a provider checks that an item comes back
// unchanged.
func isUntouchable(kind string) bool {
	switch kind {
	case "thinking", "redacted_thinking", "reasoning", "reasoning.text", "reasoning.encrypted", "reasoning.summary",
		"compaction", "compaction_summary", "context_compaction", "encrypted_content":
		return true
	default:
		return false
	}
}

// isFile reports whether a string is encrypted, a signature or the content
// of a file.
func (reader *reader) isFile(found block) bool {
	around := reader.containers[found.container]

	switch reader.word(found.key) {
	case "encrypted_content", "encrypted_index", "encrypted_stdout", "signature", "thought_signature":
		return true
	case "data":
		// Anthropic also sends plain text documents in a field `data`.
		return reader.word(around.kind) == "base64" || reader.word(around.key) == "input_audio"
	case "result":
		return reader.word(around.kind) == "image_generation_call"
	case "file_data":
		return true
	}

	head := reader.body[found.start+1 : min(found.end, found.start+128)]

	return bytes.HasPrefix(head, []byte("data:")) && bytes.Contains(head, []byte(";base64,"))
}

// readable returns the text to search. That is the raw string almost
// always, because secrets consist of characters that need no escaping. Only
// when a client writes ordinary characters as \u0041 does the string have
// to be decoded.
func readable(raw []byte) ([]byte, bool) {
	rest := raw

	for {
		position := bytes.Index(rest, []byte(`\u00`))
		if position < 0 || position+5 > len(rest) {
			return raw, false
		}

		if digit := rest[position+4]; digit >= '2' && digit <= '7' {
			break
		}

		rest = rest[position+4:]
	}

	quoted := make([]byte, 0, len(raw)+2)
	quoted = append(append(append(quoted, '"'), raw...), '"')

	return []byte(gjson.ParseBytes(quoted).String()), true
}

// quote returns a text as a JSON string. Bytes that aren't valid UTF-8 stay
// as they are.
func quote(text []byte) []byte {
	const digits = "0123456789abcdef"

	quoted := append(make([]byte, 0, len(text)+2), '"')

	for _, char := range text {
		switch {
		case char == '"' || char == '\\':
			quoted = append(quoted, '\\', char)
		case char < ' ':
			quoted = append(quoted, '\\', 'u', '0', '0', digits[char>>4], digits[char&15])
		default:
			quoted = append(quoted, char)
		}
	}

	return append(quoted, '"')
}
