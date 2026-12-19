// Package chat converts between OpenAI Chat Completions and the internal
// representation.
//
//	decode_request.go  requests of Chat Completions clients
//	decode_messages.go their conversation
//	decode_tools.go    their tools
//	encode_request.go  requests to models that only offer this format
//	encode_messages.go their conversation
//	decode_answer.go   answers of those models
//	decode_stream.go   the same as a stream
//	encode_answer.go   answers to Chat Completions clients
//	encode_stream.go   the same as a stream
//
// The facts come from OpenAI's public API specification as of December 2026.
// The format has no field for encrypted reasoning, so it is left out.
package chat

// The types that are used in both directions.
const (
	typeFunction = "function"
	typeCustom   = "custom"
	typeText     = "text"
	typeImageURL = "image_url"
	typeFile     = "file"
)

// nameLimit is the longest tool name.
const nameLimit = 64
