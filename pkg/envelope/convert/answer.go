package convert

import (
	"bytes"
	"slices"
	"strings"

	"github.com/spechtlabs/ai-gateway/pkg/protocol/scan"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/envelope"
	"github.com/spechtlabs/ai-gateway/pkg/envelope/seal"
	"github.com/spechtlabs/ai-gateway/pkg/websearch"
)

// TranslatedPrefix starts the reasoning of another provider that
// pkg/translate put into a Claude thinking block.
const TranslatedPrefix = "aigw.gpt.v1:"

// ReadablePrefix starts the signature that pkg/translate gave to a thinking
// block with the readable reasoning of another provider. Claude would refuse
// it.
const ReadablePrefix = "aigw.chat.v1:"

// AnswerOptions describe the request an answer belongs to.
type AnswerOptions struct {
	// Origin is the upstream that answers.
	Origin envelope.Origin

	// UserID is the caller, the only one who can send the content back.
	UserID string

	// Summary returns the portable summary for a compaction. It is called
	// at most once, when the answer contains a compaction, and may block. A
	// nil function or an empty text leaves the compaction unportable.
	Summary func() string

	// PlainTools is Report.PlainTools of the request. Calls of these tools
	// get an empty `encrypted_function_args`, which tells Codex that the
	// message is readable.
	PlainTools []string
}

// Answer seals the encrypted content of one answer. The same value gets the
// same envelope throughout, because streams repeat finished items. It is not
// safe for concurrent use.
type Answer struct {
	sealer  *seal.Sealer
	options AnswerOptions

	// wrapped maps a provider's value to its envelope.
	wrapped map[string]string

	// encrypted maps the ID of a call to its encrypted arguments.
	encrypted map[string][]string

	summary    string
	summarized bool
	compacted  bool
	count      int
	problem    humane.Error
	stream     stream
}

// Answer returns the sealer for one answer. The body has to be in the
// client's format.
func (converter *Converter) Answer(options AnswerOptions) *Answer {
	return &Answer{sealer: converter.sealer, options: options, wrapped: map[string]string{}, encrypted: map[string][]string{}}
}

// Whole seals a complete answer.
func (answer *Answer) Whole(body []byte) ([]byte, humane.Error) {
	sealed := answer.document(body)

	return sealed, answer.problem
}

// Sealed returns how many different values were sealed.
func (answer *Answer) Sealed() int {
	return answer.count
}

// Compacted reports whether the answer contained a compaction, and whether
// it can move to another provider.
func (answer *Answer) Compacted() (found, portable bool) {
	return answer.compacted, answer.compacted && answer.summary != ""
}

// Err returns the first problem with sealing. The content concerned was left
// out of the answer.
func (answer *Answer) Err() humane.Error {
	return answer.problem
}

// document seals one JSON document. Anything else comes back unchanged.
func (answer *Answer) document(body []byte) []byte {
	if !answer.mentions(body) || !scan.Valid(body) {
		return body
	}

	return apply(body, answer.value(gjson.ParseBytes(body), nil, 0))
}

// mentions reports whether a document needs a closer look.
func (answer *Answer) mentions(body []byte) bool {
	return bytes.Contains(body, []byte("encrypted")) ||
		bytes.Contains(body, []byte(TranslatedPrefix)) || bytes.Contains(body, []byte(ReadablePrefix)) ||
		(len(answer.encrypted) > 0 && bytes.Contains(body, []byte("function_call_arguments.done"))) ||
		bytes.Contains(body, []byte(`"`+plainNamespace+`"`)) ||
		(len(answer.options.PlainTools) > 0 && bytes.Contains(body, []byte("function_call")))
}

// value adds the edits for a container.
func (answer *Answer) value(value gjson.Result, edits []edit, depth int) []edit {
	if depth > maxDepth {
		return edits
	}

	members := partsOf(value)
	kind := ""

	if value.IsObject() {
		kind = kindOf(members)
		edits = answer.call(kind, members, edits)
	}

	for _, member := range members {
		switch {
		case isText(member.value):
			if text := member.value.String(); answer.sealable(kind, member.key, text) {
				edits = append(edits, edit{start: member.value.Index, end: member.end, text: quote(answer.wrap(text, isCompaction(kind)))})
			}
		case member.value.IsObject() || member.value.IsArray():
			if !opaque(member.key) && !isUserData(kind, member.key) {
				edits = answer.value(member.value, edits, depth+1)
			}
		}
	}

	return edits
}

// sealable reports whether a string has to be sealed.
func (answer *Answer) sealable(kind, key, text string) bool {
	if seal.IsSealed(text) {
		return false
	}

	return isEncryptedField(kind, key) || ((key == "data" || key == "signature") && (strings.HasPrefix(text, TranslatedPrefix) || strings.HasPrefix(text, ReadablePrefix)))
}

// isUserData reports whether a member belongs to a tool of the client: what
// the model passes to it, or its definition, which Responses repeats.
func isUserData(kind, key string) bool {
	return key == "tools" || key == "arguments" || (key == "input" && strings.HasSuffix(kind, "tool_use"))
}

// call handles a function call of the Responses format, either the item or
// the event with its complete arguments.
//
// The field is `encrypted_function_args: Option<Vec<String>>` of
// ResponseItem::FunctionCall in codex-rs/protocol/src/models.rs. Codex reads
// it from the item in `response.output_item.done` and ignores the events
// that carry arguments alone (process_responses_event in
// codex-rs/codex-api/src/sse/responses.rs). Other clients may not, so the
// final one of those is sealed too. Its deltas can't be: a part of an
// encrypted value has no envelope of its own.
func (answer *Answer) call(kind string, members []part, edits []edit) []edit {
	switch kind {
	case "function_call":
	case "response.function_call_arguments.done":
		return answer.arguments(valueOf(members, "arguments"), answer.encrypted[valueOf(members, "item_id").String()], edits)
	default:
		return edits
	}

	marker := valueOf(members, "encrypted_function_args")

	var names []string
	for _, name := range marker.Array() {
		names = append(names, name.String())
	}

	if len(names) > 0 {
		answer.encrypted[valueOf(members, "id").String()] = names

		return answer.arguments(valueOf(members, "arguments"), names, edits)
	}

	namespace, name := valueOf(members, "namespace").String(), valueOf(members, "name").String()
	plain := namespace == plainNamespace && slices.Contains(answer.options.PlainTools, name)

	// A provider can also leave the message readable although it was asked
	// to encrypt it, and say nothing. Codex would then pass it on as
	// encrypted, and the provider would refuse it in the next request.
	// https://github.com/openai/codex/issues/37475
	if !marker.Exists() && takesPlain(namespace, name) && readable(valueOf(members, "arguments")) {
		plain = true
	}

	switch {
	case !plain || marker.IsArray():
		return edits
	case marker.Exists():
		return append(edits, edit{start: marker.Index, end: marker.Index + len(marker.Raw), text: []byte("[]")})
	default:
		end := members[len(members)-1].end

		return append(edits, edit{start: end, end: end, text: []byte(`,"encrypted_function_args":[]`)})
	}
}

// maxWord is longer than any word and shorter than any encrypted message:
// the shortest that OpenAI's format allows has a hundred characters.
const maxWord = 64

// readable reports whether the message in the arguments of a call is text.
// Encrypted ones are one long word.
func readable(arguments gjson.Result) bool {
	if !isText(arguments) || !gjson.Valid(arguments.String()) {
		return false
	}

	message := gjson.Get(arguments.String(), "message")

	return message.Type == gjson.String && message.Str != "" && !seal.IsSealed(message.Str) &&
		(len(message.Str) < maxWord || strings.ContainsAny(message.Str, " \n"))
}

// arguments seals the named arguments of a call.
func (answer *Answer) arguments(value gjson.Result, names []string, edits []edit) []edit {
	if !isText(value) || len(names) == 0 {
		return edits
	}

	before := value.String()

	after := sealArguments(before, names, func(payload string) string { return answer.wrap(payload, false) })
	if after == before {
		return edits
	}

	return append(edits, edit{start: value.Index, end: value.Index + len(value.Raw), text: quote(after)})
}

// wrap returns the envelope of a value, always the same one for the same
// value.
func (answer *Answer) wrap(payload string, compaction bool) string {
	if sealed, known := answer.wrapped[payload]; known {
		return sealed
	}

	content := seal.Content{Origin: answer.options.Origin, UserID: answer.options.UserID, Payload: payload}
	if strings.HasPrefix(payload, websearch.PagePrefix) || strings.HasPrefix(payload, websearch.RoundPrefix) {
		content.Origin = envelope.Origin{Shared: true}
	}

	if compaction {
		answer.compacted = true
		content.Summary = answer.portable()
	}

	sealed, sealErr := answer.sealer.Seal(content)
	if sealErr != nil && answer.problem == nil {
		answer.problem = sealErr
	}

	answer.count++
	answer.wrapped[payload] = sealed

	return sealed
}

// portable asks for the summary once.
func (answer *Answer) portable() string {
	if !answer.summarized && answer.options.Summary != nil {
		answer.summarized = true
		answer.summary = answer.options.Summary()
	}

	return answer.summary
}
