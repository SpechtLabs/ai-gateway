// Package chat knows the OpenAI Chat Completions format.
//
//	chat.go   the facts of a request, and errors
//	usage.go  the token usage of a response
package chat

import (
	"encoding/json"
	"net/http"
	"slices"

	humane "github.com/sierrasoftworks/humane-errors-go"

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

	if optionsErr := openai.CheckOptions(object); optionsErr != nil {
		return nil, optionsErr
	}

	tools := object.Get("tools").Array()
	if toolsErr := openai.CheckTools(tools); toolsErr != nil {
		return nil, toolsErr
	}

	if object.Get("web_search_options").Exists() || object.Get("audio").Exists() {
		return nil, humane.New("Web search and audio are not supported in Chat Completions here, because the gateway has no price for them.", "Remove `web_search_options` and `audio`.")
	}

	others, othersErr := scan.Models(object, "messages", "metadata", "response_format")
	if othersErr != nil {
		return nil, othersErr
	}

	opening := object.Get("prompt_cache_key").String()
	if opening == "" {
		opening = protocol.Opening(object.Get("messages.0"), object.Get("messages"))
	}

	return &protocol.Request{
		Format:      protocol.FormatChat,
		Model:       model,
		OtherModels: others,
		Stream:      object.Get("stream").Bool(),
		MaxOutput:   max(object.Get("max_completion_tokens").Int(), object.Get("max_tokens").Int()),
		Tools:       len(tools) > 0,
		Effort:      object.Get("reasoning_effort").String(),
		Stores: openai.Stores(object, []string{
			"model", "messages", "tools", "tool_choice", "parallel_tool_calls", "functions", "function_call", "reasoning_effort", "store", "stream",
			"stream_options", "response_format", "max_tokens", "max_completion_tokens", "temperature", "top_p", "n", "stop", "presence_penalty",
			"frequency_penalty", "logit_bias", "logprobs", "top_logprobs", "seed", "metadata", "user", "safety_identifier", "prompt_cache_key",
			"service_tier", "verbosity", "modalities", "prediction",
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
	encoded, _ := json.Marshal(map[string]any{"error": openai.Detail(failure)}) //nolint:errchkjson // Strings only.

	return slices.Concat([]byte("data: "), encoded, []byte("\n\n"))
}
