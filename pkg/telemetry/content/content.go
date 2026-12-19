// Package content is the only way prompts and answers can get into traces.
//
//	content.go  the Recorder and its modes
//	redact.go   removes secrets and personal data
//	stream.go   puts the pieces of a streamed answer back together
//
// There are three modes. With `none` the recorder never asks for the
// content, so it can't leak it. With `redacted` it removes secrets, e-mail
// addresses, phone numbers and the names from the user's token. With `full`
// it records everything.
//
// Redaction is a safety net, not a promise. It can't know the names of
// other people, for example.
package content

import (
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/guard/secret"
)

// The attributes. The GenAI conventions have attributes for messages too,
// but prescribe a structure of their own for them. These hold what was sent.
const (
	// AttributeInput holds the request.
	AttributeInput = attribute.Key("aigw.content.input")

	// AttributeOutput holds the answer.
	AttributeOutput = attribute.Key("aigw.content.output")
)

// defaultLimit is the length of one attribute in bytes.
const defaultLimit = 64 << 10

// cutMark ends content that was too long.
const cutMark = "[CUT]"

// Person is the user whose own data is removed.
type Person struct {
	// Names are the names in the user's token: display name, sign-in name
	// and e-mail address.
	Names []string
}

// Recorder writes content to spans. A nil one records nothing. It is safe
// for concurrent use.
type Recorder struct {
	full    bool
	scanner *secret.Scanner
	limit   int
}

// Option configures a Recorder.
type Option func(*Recorder)

// WithScanner sets the search for secrets. The mode `redacted` needs it.
func WithScanner(scanner *secret.Scanner) Option {
	return func(recorder *Recorder) { recorder.scanner = scanner }
}

// WithLimit sets how many bytes of a request or an answer are recorded.
func WithLimit(limit int) Option {
	return func(recorder *Recorder) { recorder.limit = limit }
}

// New returns a recorder for config.ContentRedacted or config.ContentFull.
// For config.ContentNone it returns nil, and also for a mode it doesn't
// know, and for `redacted` without a scanner: when in doubt, nothing is
// recorded.
func New(mode string, options ...Option) *Recorder {
	recorder := &Recorder{limit: defaultLimit}

	for _, option := range options {
		option(recorder)
	}

	switch {
	case mode == config.ContentFull:
		recorder.full = true

		return recorder
	case mode == config.ContentRedacted && recorder.scanner != nil:
		return recorder
	default:
		return nil
	}
}

// Input records a request. It calls content only if the result will be
// recorded.
func (recorder *Recorder) Input(span trace.Span, person Person, content func() []byte) {
	recorder.record(span, AttributeInput, person, content)
}

// Output records an answer, either a complete body or a whole stream of
// server-sent events. It calls content only if the result will be recorded.
// Never pass a part of a stream: a name that is cut in two isn't found.
func (recorder *Recorder) Output(span trace.Span, person Person, content func() []byte) {
	recorder.record(span, AttributeOutput, person, content)
}

func (recorder *Recorder) record(span trace.Span, key attribute.Key, person Person, content func() []byte) {
	if recorder == nil || span == nil || !span.IsRecording() {
		return
	}

	text := string(content())
	if !recorder.full {
		text = newRedactor(recorder.scanner, person, recorder.limit).document(text)
	}

	span.SetAttributes(key.String(cut(text, recorder.limit)))
}

// cut shortens a text without splitting a character.
func cut(text string, limit int) string {
	if len(text) <= limit {
		return text
	}

	end := max(0, limit-len(cutMark))
	for end > 0 && text[end]&0xC0 == 0x80 {
		end--
	}

	return text[:end] + cutMark
}
