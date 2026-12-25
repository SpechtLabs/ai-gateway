// Package fallback runs the models a request lists for the case that the
// first one declines to answer. Anthropic's own API does that by itself;
// Bedrock, Foundry and every other upstream answer with the refusal, and
// here the gateway asks the next model.
//
// A model declines with `stop_reason: "refusal"` and the status 200. A rate
// limit or an error is no refusal, and the gateway's failover between
// upstreams deals with those.
// https://platform.claude.com/docs/en/build-with-claude/refusals-and-fallback/server-side-fallback
package fallback

import (
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"

	"github.com/spechtlabs/ai-gateway/pkg/protocol/scan"
)

const (
	// Field is where a request lists the models.
	Field = "fallbacks"

	// MaxEntries is how many models Anthropic's API takes in the list.
	MaxEntries = 3
)

// Plan is the list of one request.
type Plan struct {
	// Model is the model the request asks for.
	Model string

	// Stream is set when the answer is a stream.
	Stream bool

	// Entries are the models to ask after a refusal, in their order.
	Entries []Entry
}

// Entry is one model of the list, with the settings for its attempt.
type Entry struct {
	// Model is the name the client gave.
	Model string

	settings gjson.Result
}

// Read returns the plan of a request in Anthropic's format. It has none
// when the request lists no models, or lists them in a way that Anthropic's
// API refuses: then the request goes on as it is.
func Read(request scan.Object) (Plan, bool) {
	list := request.Get(Field)
	if !list.IsArray() {
		return Plan{}, false
	}

	plan := Plan{Model: request.Get("model").String(), Stream: request.Get("stream").Bool()}

	for _, entry := range list.Array() {
		model := entry.Get("model")
		if !entry.IsObject() || model.Type != gjson.String || model.Str == "" {
			return Plan{}, false
		}

		plan.Entries = append(plan.Entries, Entry{Model: model.Str, settings: entry})
	}

	if len(plan.Entries) == 0 || len(plan.Entries) > MaxEntries {
		return Plan{}, false
	}

	return plan, true
}

// settings are the fields an entry can set for its attempt.
func settings() []string {
	return []string{"max_tokens", "thinking", "output_config", "speed"}
}

// Body returns the request for one entry: the original one with the
// entry's model and settings, and without the list. Each attempt starts
// from the original request, never from the attempt before. A setting of
// `null` is removed, so that the model's default applies.
func (plan Plan) Body(original []byte, index int) []byte {
	entry := plan.Entries[index]

	// Setting a top-level field of a valid JSON object can't fail.
	body, _ := sjson.DeleteBytes(original, Field)
	body, _ = sjson.SetBytes(body, "model", entry.Model)

	for _, name := range settings() {
		value := entry.settings.Get(name)

		switch {
		case !value.Exists():
		case value.Type == gjson.Null:
			body, _ = sjson.DeleteBytes(body, name)
		default:
			body, _ = sjson.SetRawBytes(body, name, []byte(value.Raw))
		}
	}

	return body
}
