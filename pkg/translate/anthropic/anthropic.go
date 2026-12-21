// Package anthropic converts between Anthropic Messages and the internal
// representation.
//
//	model.go           what differs between Claude models
//	decode_request.go  requests of Messages clients
//	decode_blocks.go   the content of their messages
//	decode_tools.go    their tools
//	encode_request.go  requests to Claude
//	turns.go           the order of turns that Claude accepts
//	encode_blocks.go   the content of those turns
//	decode_answer.go   answers of Claude
//	decode_stream.go   the same as a stream
//	encode_answer.go   answers to Messages clients
//	encode_stream.go   the same as a stream
//	errors.go          error bodies in both directions
//
// The facts come from Anthropic's public documentation as of December 2026.
package anthropic

// The types of content blocks that are used in both directions.
const (
	typeText             = "text"
	typeImage            = "image"
	typeDocument         = "document"
	typeToolUse          = "tool_use"
	typeToolResult       = "tool_result"
	typeThinking         = "thinking"
	typeRedactedThinking = "redacted_thinking"
	typeServerToolUse    = "server_tool_use"
	typeSearchResult     = "web_search_tool_result"
	typeBase64           = "base64"
	typeURL              = "url"
)

// nameLimit is the longest tool name.
const nameLimit = 128

const webSearch = "web_search"

// advisorTool starts the type of the advisor and of its answers.
// https://platform.claude.com/docs/en/agents-and-tools/tool-use/advisor-tool
const advisorTool = "advisor_"
