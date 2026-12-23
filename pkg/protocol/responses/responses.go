// Package responses knows the OpenAI Responses format.
//
//	responses.go  the facts of a request, and errors
//	usage.go      the token usage of a response
package responses

import (
	"net/http"
	"slices"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/protocol/openai"
	"github.com/spechtlabs/ai-gateway/pkg/protocol/scan"
)

// Codec implements protocol.Codec.
type Codec struct{}

var _ protocol.Codec = Codec{}

// Parse implements protocol.Codec.
func (Codec) Parse(body []byte) (*protocol.Request, humane.Error) {
	object, parseErr := scan.Parse(body)
	if parseErr != nil {
		return nil, parseErr
	}

	model, modelErr := openai.Model(object)
	if modelErr != nil {
		return nil, modelErr
	}

	tools := object.Get("tools").Array()

	if optionsErr := openai.CheckOptions(object); optionsErr != nil {
		return nil, optionsErr
	}

	if toolsErr := openai.CheckTools(tools); toolsErr != nil {
		return nil, toolsErr
	}

	others, othersErr := scan.Models(object, "input", "instructions", "metadata", "client_metadata", "text")
	if othersErr != nil {
		return nil, othersErr
	}

	opening := object.Get("prompt_cache_key").String()
	if opening == "" {
		opening = protocol.Opening(object.Get("instructions"), object.Get("input"))
	}

	return &protocol.Request{
		Format:      protocol.FormatResponses,
		Model:       model,
		OtherModels: others,
		Stream:      object.Get("stream").Bool(),
		MaxOutput:   object.Get("max_output_tokens").Int(),
		Tools:       len(tools) > 0,
		Effort:      object.Get("reasoning").Get("effort").String(),
		WebSearch:   slices.ContainsFunc(tools, func(tool gjson.Result) bool { return strings.HasPrefix(tool.Get("type").String(), "web_search") }),
		MCP:         scan.MCPServers(tools),
		Stores: openai.Stores(object, []string{
			"model", "input", "instructions", "tools", "tool_choice", "parallel_tool_calls", "max_tool_calls", "reasoning", "store", "stream",
			"stream_options", "include", "text", "truncation", "max_output_tokens", "temperature", "top_p", "top_logprobs", "metadata",
			"client_metadata", "user", "safety_identifier", "prompt_cache_key", "service_tier", "context_management", "background",
		}, tools),
		Opening: opening,
		Body:    object,
	}, nil
}

// WriteError implements protocol.Codec.
func (Codec) WriteError(writer http.ResponseWriter, failure protocol.Failure) {
	openai.WriteError(writer, failure)
}

// StreamError implements protocol.Codec.
func (Codec) StreamError(failure protocol.Failure) []byte {
	encoded := protocol.EncodeError(map[string]any{
		"type": "response.failed",
		"response": map[string]any{
			"id": failure.RequestID, "object": "response", "status": "failed", "output": []any{}, "error": openai.Detail(failure),
		},
	})

	return slices.Concat([]byte("event: response.failed\ndata: "), encoded, []byte("\n\n"))
}
