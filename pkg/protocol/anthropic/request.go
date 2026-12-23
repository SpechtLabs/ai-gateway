// Package anthropic knows the Anthropic Messages format: what a request
// names, what a response used, and what an error looks like.
//
//	request.go   the facts of a request
//	usage.go     the token usage of a response
//	errors.go    errors in the client's format
//	models.go    the model list
package anthropic

import (
	"fmt"
	"slices"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/protocol/scan"
)

// dynamicFiltering is the first version of the web tools that runs code,
// which Anthropic doesn't offer without storing data.
const dynamicFiltering = "20260209"

// Codec implements protocol.Codec.
type Codec struct{}

var _ protocol.Codec = Codec{}

// Parse implements protocol.Codec.
func (Codec) Parse(body []byte) (*protocol.Request, humane.Error) {
	object, parseErr := scan.Parse(body)
	if parseErr != nil {
		return nil, parseErr
	}

	model := object.Get("model")
	if model.Type != gjson.String || model.String() == "" {
		return nil, humane.New("The request has no `model`.", "Set `model` to a name from `GET /v1/models`.")
	}

	if unpricedErr := checkPrice(object); unpricedErr != nil {
		return nil, unpricedErr
	}

	others, othersErr := scan.Models(object, "messages", "system", "metadata")
	if othersErr != nil {
		return nil, othersErr
	}

	tools := object.Get("tools").Array()

	return &protocol.Request{
		Format:      protocol.FormatMessages,
		Model:       model.String(),
		OtherModels: others,
		Stream:      object.Get("stream").Bool(),
		MaxOutput:   object.Get("max_tokens").Int(),
		Tools:       len(tools) > 0,
		Effort:      object.Get("output_config").Get("effort").String(),
		WebSearch:   slices.ContainsFunc(tools, func(tool gjson.Result) bool { return strings.HasPrefix(tool.Get("type").String(), "web_search_") }),
		MCP:         scan.MCPServers(tools, object.Get("mcp_servers").Array()...),
		Stores:      stores(object, tools),
		Opening:     protocol.Opening(object.Get("system"), object.Get("messages")),
		Body:        object,
	}, nil
}

// checkPrice refuses options with a price the configuration can't express.
func checkPrice(object scan.Object) humane.Error {
	if object.Get("speed").String() == "fast" {
		return humane.New("Fast mode is not supported here.", "Turn it off, in Claude Code with `/fast`.")
	}

	if place := object.Get("inference_geo").String(); place != "" && place != "global" {
		return humane.New(fmt.Sprintf("`inference_geo: %q` is not supported here.", place), "Leave it out. The gateway's configuration decides where requests run.")
	}

	if fallbacks := object.Get("fallbacks"); fallbacks.Type == gjson.String {
		return humane.New(fmt.Sprintf("`fallbacks: %q` lets the provider choose a model, which would bypass your organization's model rules.", fallbacks.String()),
			"List the fallback models by name.")
	}

	for _, tool := range object.Get("tools").Array() {
		if strings.HasPrefix(tool.Get("type").String(), "code_execution_") {
			return humane.New("The code execution tool is not supported here, because the gateway has no price for it.", "Remove the tool, or run the code on your side.")
		}
	}

	return nil
}

// stores names everything that Anthropic's documentation doesn't list as
// available with zero data retention.
func stores(object scan.Object, tools []gjson.Result) []string {
	eligible := []string{
		"model", "messages", "system", "tools", "tool_choice", "metadata", "max_tokens", "stream", "stop_sequences",
		"temperature", "top_p", "top_k", "thinking", "output_config", "output_format", "context_management",
		"service_tier", "speed", "inference_geo", "fallbacks", "cache_control",
	}

	var found []string

	for _, key := range object.Keys() {
		if !slices.Contains(eligible, key) {
			found = append(found, key)
		}
	}

	for _, tool := range tools {
		if kind := tool.Get("type").String(); !eligibleTool(kind) {
			found = append(found, kind)
		}
	}

	slices.Sort(found)

	return found
}

func eligibleTool(kind string) bool {
	if kind == "" || kind == "custom" {
		return true
	}

	for _, prefix := range []string{"web_search_", "web_fetch_"} {
		if version, isWeb := strings.CutPrefix(kind, prefix); isWeb {
			return version < dynamicFiltering
		}
	}

	return slices.ContainsFunc([]string{"bash_", "text_editor_", "memory_", "computer_", "browser_", "tool_search_", "advisor_"},
		func(prefix string) bool { return strings.HasPrefix(kind, prefix) })
}
