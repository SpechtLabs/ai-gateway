// Package protocol names the API formats the gateway speaks. Each has its own
// package below this one.
//
//	format.go    the formats
//	request.go   the facts every request has, and the Codec interface
//	codecs/      all codecs by format
//	openai/      what OpenAI's formats share
//	anthropic/   Anthropic Messages
//	responses/   OpenAI Responses
//	chat/        OpenAI Chat Completions
//	systemone/   TypeSafe System One decisions
//	scan/        reads and edits JSON fields without decoding the body
//	sse/         server-sent events
package protocol

// Format is an API format.
type Format string

// The formats.
const (
	// FormatMessages is Anthropic Messages.
	FormatMessages Format = "messages"

	// FormatResponses is OpenAI Responses.
	FormatResponses Format = "responses"

	// FormatChat is OpenAI Chat Completions.
	FormatChat Format = "chat"

	// FormatSystemOne is TypeSafe System One.
	FormatSystemOne Format = "systemone"
)

// Operation is what a call does.
type Operation string

// The operations.
const (
	// OperationGenerate produces an answer.
	OperationGenerate Operation = "generate"

	// OperationCountTokens only counts. It exists for Messages.
	OperationCountTokens Operation = "count_tokens"

	// OperationCompact shortens a conversation. It exists for Responses.
	OperationCompact Operation = "compact"

	// OperationSearch searches the web without a model. Codex asks for it.
	OperationSearch Operation = "search"
)
