package convert

import (
	"strings"

	"github.com/spechtlabs/ai-gateway/pkg/protocol/scan"

	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/envelope/seal"
)

// escapedQuote surrounds a string inside the arguments of a function call,
// which are JSON inside a JSON string.
const escapedQuote = `\"`

// arguments replaces the sealed strings inside the arguments of a function
// call. A client drops `encrypted_function_args` before it sends the call
// back (codex-rs/core/src/client.rs does so for every provider but OpenAI),
// so only the prefix tells which argument is encrypted.
//
// A sealed value needs no escaping, so it can be found in the raw text. That
// also leaves the other arguments as they are, down to the last escape.
func (walker *walker) arguments(value gjson.Result) {
	for offset := 0; walker.problem == nil; {
		start := strings.Index(value.Raw[offset:], escapedQuote+seal.Prefix)
		if start < 0 {
			return
		}

		start += offset + len(escapedQuote)

		length := strings.Index(value.Raw[start:], escapedQuote)
		if length < 0 {
			return
		}

		walker.argument(value.Raw[start:start+length], value.Index+start)
		offset = start + length
	}
}

// argument replaces one sealed string.
func (walker *walker) argument(sealed string, position int) {
	payload, _, readable := walker.resolve(sealed)
	if !readable {
		walker.report.Arguments++

		payload = lostMessage
	}

	if walker.verifying && readable {
		return
	}

	walker.edits = append(walker.edits, edit{start: position, end: position + len(sealed), text: nested(payload)})
}

// nested escapes a text for a JSON string inside a JSON string.
func nested(text string) []byte {
	inner := quote(text)
	outer := quote(string(inner[1 : len(inner)-1]))

	return outer[1 : len(outer)-1]
}

// sealArguments returns the arguments of a call with the named ones sealed.
// The names come from `encrypted_function_args`. All of Codex's tests name
// top-level arguments, and what a provider sends for a nested one isn't
// documented, so a name that isn't found is ignored.
func sealArguments(arguments string, names []string, wrap func(payload string) string) string {
	if !scan.Valid([]byte(arguments)) {
		return arguments
	}

	var edits []edit

	for _, member := range partsOf(gjson.Parse(arguments)) {
		for _, name := range names {
			if member.key == name && isText(member.value) && !seal.IsSealed(member.value.String()) {
				edits = append(edits, edit{start: member.value.Index, end: member.end, text: quote(wrap(member.value.String()))})

				break
			}
		}
	}

	return string(apply([]byte(arguments), edits))
}
