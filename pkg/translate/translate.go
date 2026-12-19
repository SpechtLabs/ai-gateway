// Package translate converts requests and answers between API formats. Every
// direction goes through one internal representation.
//
// What has no equivalent on the other side is handled by one rule: a lost
// optimization, such as a cache hint, is dropped and reported; a lost
// meaning, such as an unsupported server tool, is an error that names it.
//
//	translate.go  the contract
//	direction.go  which pairs of formats can be converted
//	request.go    the entry point for requests
//	response.go   the entry point for answers, whole and as a stream
//	errorbody.go  the entry point for error bodies
//	ir/           the internal representation
//	wire/         writes JSON and reads server-sent events
//	anthropic/    to and from Anthropic Messages
//	responses/    to and from OpenAI Responses
//	chat/         to and from OpenAI Chat Completions
//	openai/       the error bodies that both OpenAI formats share
package translate

import (
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/translate/ir"
)

// Direction is a pair of formats.
type Direction struct {
	// Client is the format the client speaks.
	Client protocol.Format

	// Upstream is the format the provider speaks.
	Upstream protocol.Format
}

// Options adjust the conversion of a request.
type Options struct {
	// Model is the string the provider receives.
	Model string

	// DefaultMaxOutput is used when the client sends no limit and the
	// provider requires one.
	DefaultMaxOutput int64

	// Cache adds Anthropic's cache markers to requests of clients that
	// can't set them.
	Cache bool
}

// Request is a converted request.
type Request struct {
	// Body is in the provider's format.
	Body []byte

	// Dropped names what was left out, as paths of the client's format. It
	// never holds values. List indexes are left out too: `input[].phase`
	// stands for all items.
	Dropped []string

	// Response is what NewResponse needs to know about this request.
	Response ResponseOptions
}

// ResponseOptions adjust the conversion of an answer. Take them from
// Request.Response, and add what the request doesn't know.
type ResponseOptions struct {
	// Model is the name the client asked for. Answers carry it instead of the
	// provider's.
	Model string

	// Tools finds the client's tools by the names the provider uses.
	Tools ir.Origins

	// StreamUsage is set when a Chat Completions client asked for the usage
	// at the end of a stream.
	StreamUsage bool

	// Created is when the answer began, in seconds since 1970. Only the
	// OpenAI formats have it. Set it from a clock.
	Created int64

	// RepeatOutput makes the last event of a Responses stream repeat the
	// whole output, as OpenAI does. Codex doesn't read it. OpenAI's SDKs
	// need it for their final response object. It keeps the whole answer in
	// memory until the end, so it is off by default.
	RepeatOutput bool
}

// Response converts one answer back to the client's format.
type Response interface {
	// Whole converts a complete answer.
	Whole(body []byte) ([]byte, error)

	// Feed converts the next bytes of a stream and returns what the client
	// gets for them, which can be nothing.
	Feed(chunk []byte) []byte

	// Close returns what is left at the end of a stream. A stream that
	// broke off ends with the client format's error event.
	Close() []byte
}
