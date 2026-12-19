package convert

import (
	"bytes"
	"slices"

	"github.com/tidwall/gjson"
)

// edit replaces a part of a body.
type edit struct {
	start, end int
	text       []byte
}

// apply returns the body with the edits, or the body itself without any.
// The edits must not overlap.
func apply(body []byte, edits []edit) []byte {
	if len(edits) == 0 {
		return body
	}

	slices.SortStableFunc(edits, func(left, right edit) int { return left.start - right.start })

	size := len(body)
	for _, change := range edits {
		size += len(change.text) - (change.end - change.start)
	}

	result, position := make([]byte, 0, size), 0

	for _, change := range edits {
		result = append(result, body[position:change.start]...)
		result = append(result, change.text...)
		position = change.end
	}

	return append(result, body[position:]...)
}

// part is a member of an object or an element of an array.
type part struct {
	// key is empty for elements.
	key string

	// start and end include the key.
	start, end int

	value gjson.Result
}

// partsOf lists the members or elements of a container. The positions are
// those of the body the container was parsed from.
func partsOf(container gjson.Result) []part {
	var parts []part

	container.ForEach(func(key, value gjson.Result) bool {
		entry := part{start: value.Index, end: value.Index + len(value.Raw), value: value}

		if key.Type == gjson.String {
			entry.key, entry.start = key.String(), key.Index
		}

		parts = append(parts, entry)

		return true
	})

	return parts
}

// removals returns the edits that take out some parts with their commas.
func removals(parts []part, removed []bool) []edit {
	var edits []edit

	// Parts at the beginning go together with the comma behind them.
	leading := 0
	for leading < len(parts) && removed[leading] {
		leading++
	}

	switch {
	case leading == 0:
	case leading == len(parts):
		return []edit{{start: parts[0].start, end: parts[leading-1].end}}
	default:
		edits = append(edits, edit{start: parts[0].start, end: parts[leading].start})
	}

	// All others go with the comma in front of them.
	for index := leading + 1; index < len(parts); index++ {
		if removed[index] {
			edits = append(edits, edit{start: parts[index-1].end, end: parts[index].end})
		}
	}

	return edits
}

// quote returns a string as JSON. Unlike the standard library it leaves
// bytes that aren't valid UTF-8 and characters such as `<` alone, so a value
// goes out exactly as it came in.
func quote(value string) []byte {
	const digits = "0123456789abcdef"

	quoted := make([]byte, 0, len(value)+2)
	quoted = append(quoted, '"')

	for index := range len(value) {
		switch char := value[index]; {
		case char == '"' || char == '\\':
			quoted = append(quoted, '\\', char)
		case char == '\n':
			quoted = append(quoted, '\\', 'n')
		case char < ' ':
			quoted = append(quoted, '\\', 'u', '0', '0', digits[char>>4], digits[char&15])
		default:
			quoted = append(quoted, char)
		}
	}

	return append(quoted, '"')
}

// textPart returns a JSON object with a type and a text.
func textPart(kind, text string) []byte {
	return slices.Concat([]byte(`{"type":"`+kind+`","text":`), quote(text), []byte(`}`))
}

// isText reports whether a value is a string with something in it.
func isText(value gjson.Result) bool {
	return value.Type == gjson.String && len(value.Raw) > len(`""`)
}

// filled reports whether a value is an array or a string with something in
// it.
func filled(value gjson.Result) bool {
	if value.IsArray() {
		return len(bytes.TrimSpace([]byte(value.Raw[1:len(value.Raw)-1]))) > 0
	}

	return isText(value)
}
