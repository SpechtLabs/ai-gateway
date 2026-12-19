package ir

import (
	"strings"

	"github.com/tidwall/gjson"
)

// ObjectSchema makes sure that a schema says it is an object. Claude requires
// that, and OpenAI clients can leave it out.
func ObjectSchema(schema string) string {
	parsed := gjson.Parse(schema)
	if !parsed.IsObject() {
		return `{"type":"object","properties":{}}`
	}

	if parsed.Get("type").Exists() {
		return schema
	}

	rest := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(schema), "{"))
	if rest == "}" {
		return `{"type":"object","properties":{}}`
	}

	return `{"type":"object",` + rest
}

// PlainSchema removes the marker with which Codex asks for encrypted
// arguments. It reports whether there was one. Only OpenAI can encrypt them.
func PlainSchema(schema string) (string, bool) {
	const marker = `"encrypted"`

	if !strings.Contains(schema, marker) {
		return schema, false
	}

	var plain strings.Builder

	found := strip(&plain, gjson.Parse(schema), true)
	if !found {
		return schema, false
	}

	return plain.String(), true
}

// strip copies a value without the marker. The keys below `properties` are
// names of parameters, and one could be called `encrypted`.
func strip(target *strings.Builder, value gjson.Result, isSchema bool) bool {
	if !value.IsObject() && !value.IsArray() {
		target.WriteString(value.Raw)

		return false
	}

	found, first := false, true
	opening, closing := byte('{'), byte('}')

	if value.IsArray() {
		opening, closing = '[', ']'
	}

	target.WriteByte(opening)

	value.ForEach(func(key, entry gjson.Result) bool {
		if isSchema && key.String() == "encrypted" && entry.Type == gjson.True {
			found = true

			return true
		}

		if !first {
			target.WriteByte(',')
		}

		first = false

		if key.Exists() && value.IsObject() {
			target.WriteString(key.Raw)
			target.WriteByte(':')
		}

		found = strip(target, entry, !isSchema || key.String() != "properties") || found

		return true
	})

	target.WriteByte(closing)

	return found
}
