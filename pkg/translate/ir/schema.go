package ir

import (
	"slices"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"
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

// CheckSchemas refuses a tool whose parameters aren't an object, such as
// `{"type":"string"}`. Some providers take such a tool and others answer
// with an error that names none of it, so the request stops here with one
// that does. The schema can't be repaired: wrapping it in an object would
// change what the model sends, and the client waits for the other shape.
func CheckSchemas(tools []Tool) humane.Error {
	for _, tool := range tools {
		kind := gjson.Get(tool.Schema, "type")
		if tool.Schema == "" || !kind.Exists() || kind.String() == "object" {
			continue
		}

		// Only a word of JSON Schema is repeated. Anything else is the
		// client's content.
		named := "another type"

		switch {
		case kind.IsArray():
			named = "a list of types"
		case slices.Contains([]string{"string", "array", "number", "integer", "boolean", "null"}, kind.String()):
			named = "`" + kind.String() + "`"
		}

		return humane.New("The parameters of a tool are a schema of the type "+named+", and this model only takes tools whose parameters are an object.",
			"Give the tool the parameters `{\"type\":\"object\",\"properties\":{\"value\":…}}` with your schema as the one property.",
			"Or choose a model that supports your client's API format directly.")
	}

	return nil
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
