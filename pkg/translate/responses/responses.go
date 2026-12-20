// Package responses converts between OpenAI Responses and the internal
// representation.
//
//	decode_request.go  requests of Responses clients such as Codex
//	decode_items.go    the items of their conversation
//	decode_tools.go    their tools
//	encode_request.go  requests to OpenAI models
//	decode_answer.go   answers of OpenAI models
//	decode_stream.go   the same as a stream
//	encode_answer.go   answers to Responses clients
//	encode_stream.go   the same as a stream
//	items.go           the items that both kinds of answers consist of
//
// The facts come from OpenAI's public API specification and from the source
// of Codex (github.com/openai/codex, commit bdf9511), both as of December
// 2026.
package responses

// The types of items and content parts that are used in both directions.
const (
	typeMessage           = "message"
	typeReasoning         = "reasoning"
	typeFunctionCall      = "function_call"
	typeFunctionOutput    = "function_call_output"
	typeCustomCall        = "custom_tool_call"
	typeCustomOutput      = "custom_tool_call_output"
	typeLocalShell        = "local_shell"
	typeLocalShellCall    = "local_shell_call"
	typeLocalShellOutput  = "local_shell_call_output"
	typeToolSearch        = "tool_search"
	typeToolSearchCall    = "tool_search_call"
	typeToolSearchOutput  = "tool_search_output"
	typeWebSearchCall     = "web_search_call"
	typeInputText         = "input_text"
	typeInputImage        = "input_image"
	typeInputFile         = "input_file"
	typeOutputText        = "output_text"
	typeRefusal           = "refusal"
	typeSummaryText       = "summary_text"
	fieldEncryptedContent = "encrypted_content"
	webSearch             = "web_search"
)

// nameLimit is the longest tool name.
const nameLimit = 128
