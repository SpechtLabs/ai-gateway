// Package convert finds encrypted content in requests and answers, whatever
// item or field it is in, and edits the bodies in place. Everything it
// doesn't have to change stays byte for byte the same.
//
//	convert.go    the entry point for requests
//	walk.go       goes through a request
//	items.go      what happens to an item the target can't read
//	arguments.go  encrypted arguments inside a function call
//	tools.go      removes the markers that ask for encrypted arguments
//	answer.go     seals the encrypted content of answers
//	stream.go     the same for server-sent events
//	refusal.go    recognizes a provider that refused encrypted content
//	json.go       members, elements, quoting and edits of JSON text
//	errors.go     why a request can't be converted
//
// The result depends on nothing but the request, so the same conversation
// gives the same bytes on every turn and prompt caches hold.
//
// Text stays text: a sealed value that somebody pasted into a message, or
// that a tool printed, is neither opened nor converted, because no provider
// tries to decrypt it there.
package convert

import (
	"bytes"

	"github.com/spechtlabs/ai-gateway/pkg/protocol/scan"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/envelope"
	"github.com/spechtlabs/ai-gateway/pkg/envelope/seal"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
)

// Converter converts requests and seals answers. It is safe for concurrent
// use.
type Converter struct {
	sealer *seal.Sealer
}

// New returns a converter that opens and seals with the sealer.
func New(sealer *seal.Sealer) *Converter {
	return &Converter{sealer: sealer}
}

// Request is a request body on its way to a provider.
type Request struct {
	// Format is the format the body is in, which is the client's.
	Format protocol.Format

	// Body is the client's request. It isn't changed.
	Body []byte

	// UserID is the caller. Values sealed for somebody else are refused.
	UserID string

	// Target is the upstream that is about to receive the request.
	Target envelope.Origin

	// Everything treats all encrypted content as unreadable, also what the
	// target produced, and native thinking blocks too. It is for the second
	// attempt, after a provider refused the first.
	Everything bool

	// PlainArguments removes the markers that make a provider encrypt
	// messages between Codex agents.
	PlainArguments bool
}

// Report counts what happened to a request. It never holds content.
type Report struct {
	// Opened values came from the target or its boundary.
	Opened int

	// Reasoning items lost their encrypted part or were removed.
	Reasoning int

	// Compactions were replaced by their portable summary.
	Compactions int

	// Messages between agents, and other encrypted parts of a message or a
	// tool result, were replaced by a note.
	Messages int

	// Arguments of function calls were replaced by a note.
	Arguments int

	// Searches lost their results, and Citations their source.
	Searches, Citations int

	// Other fields were removed from items that work without them.
	Other int

	// Foreign counts the converted values without our envelope. After the
	// migration from another gateway this should be zero.
	Foreign int

	// Unreadable counts the converted values that have our envelope but are
	// damaged, or whose key is gone.
	Unreadable int

	// Origins lists, without repeats and in the order of the request, where
	// converted values came from. If Messages or Arguments isn't zero, ask
	// one of these first, because an agent's message has no replacement.
	Origins []envelope.Origin

	// PlainTools names the tools whose markers were removed. Hand it to
	// AnswerOptions.
	PlainTools []string
}

// Converted returns how many items the target would not have understood.
func (report Report) Converted() int {
	return report.Reasoning + report.Compactions + report.Messages + report.Arguments +
		report.Searches + report.Citations + report.Other
}

// Request returns the body as the target can read it. Without anything to
// change it returns the same slice.
//
// The error is a *CompactionError, a *NestingError, a *LeftoverError or the
// *seal.UserError of a value that belongs to somebody else. Nothing may be
// sent then.
func (converter *Converter) Request(request Request) ([]byte, Report, humane.Error) {
	if !relevant(request) {
		return request.Body, Report{}, nil
	}

	if !scan.Valid(request.Body) {
		return nil, Report{}, humane.New("The request body is not valid JSON.", "Send a JSON object.")
	}

	first := &walker{sealer: converter.sealer, request: request, opened: map[string]struct{}{}}
	first.root()

	if first.problem != nil {
		return nil, Report{}, first.problem
	}

	converted := apply(request.Body, first.edits)

	// The check at the exit: go through the result again and accept only
	// values that were just opened for this target.
	request.Body = converted
	second := &walker{request: request, opened: first.opened, verifying: true}
	second.root()

	if second.problem != nil || len(second.edits) > 0 {
		return nil, Report{}, newLeftoverError()
	}

	return converted, first.report, nil
}

// relevant reports whether a body can contain anything to do. Most don't,
// and searching for a few words is much faster than reading the JSON.
//
// Someone could hide a field name from this search with JSON escapes. That
// only gets their own request refused by the provider.
func relevant(request Request) bool {
	return request.Everything || mentions(request.Body, request.PlainArguments)
}

// mentions reports whether a part of a request needs a closer look.
func mentions(part []byte, plainArguments bool) bool {
	// One search rules out three of the words below for almost every part.
	if bytes.Contains(part, []byte("encrypted")) &&
		(bytes.Contains(part, []byte("encrypted_")) ||
			bytes.Contains(part, []byte("reasoning.encrypted")) ||
			(plainArguments && bytes.Contains(part, []byte(`"encrypted"`)))) {
		return true
	}

	return bytes.Contains(part, []byte(seal.Prefix)) || bytes.Contains(part, []byte(litellmItemID))
}
