package anthropic

import (
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/translate/ir"
	"github.com/spechtlabs/ai-gateway/pkg/translate/wire"
)

// RequestOptions adjust a request to Claude.
type RequestOptions struct {
	// Model is the string the provider receives.
	Model string

	// DefaultMaxOutput is used when the client sends no limit, because
	// Messages requires one.
	DefaultMaxOutput int64

	// Cache adds cache markers.
	Cache bool
}

// encoder writes one request.
type encoder struct {
	*wire.Writer

	request *ir.Request
	options RequestOptions
	traits  traits
}

// EncodeRequest writes a request to Claude. The origins are needed to read
// the answer.
func EncodeRequest(request *ir.Request, options RequestOptions) ([]byte, ir.Origins, humane.Error) {
	const overhead = 4096

	encode := &encoder{
		Writer: wire.NewWriter(request.Size() + overhead), request: request, options: options, traits: traitsOf(options.Model),
	}

	origins, flattenErr := ir.Flatten(request.Tools, nameLimit)
	if flattenErr != nil {
		return nil, nil, flattenErr
	}

	encode.Object()
	encode.Text("model", options.Model)

	for _, part := range []func() humane.Error{encode.limits, encode.sampling, encode.thinking, encode.tools, encode.choice, encode.conversation} {
		if problem := part(); problem != nil {
			return nil, nil, problem
		}
	}

	encode.EndObject()

	return encode.Bytes(), origins, nil
}

func (encode *encoder) limits() humane.Error {
	limit := encode.request.MaxOutput
	if limit == 0 {
		limit = encode.options.DefaultMaxOutput
	}

	if limit <= 0 {
		return humane.New("This model needs a limit for the length of the answer.",
			"Set the maximum output tokens in the request.", "Ask an administrator to configure a default for this model.")
	}

	encode.Number("max_tokens", limit)
	encode.Flag("stream", encode.request.Stream)

	return nil
}

func (encode *encoder) sampling() humane.Error {
	request := encode.request

	for _, field := range []struct{ name, value string }{{"temperature", request.Temperature}, {"top_p", request.TopP}} {
		switch {
		case field.value == "":
		case encode.traits.sampling:
			encode.RawField(field.name, field.value)
		default:
			// Newer models answer these with a 400.
			request.Report.Drop(field.name)
		}
	}

	if len(request.Stop) > 0 {
		encode.Key("stop_sequences")
		encode.Array()

		for _, stop := range request.Stop {
			encode.String(stop)
		}

		encode.EndArray()
	}

	if request.Verbosity != "" {
		request.Report.Drop(request.Paths.Verbosity)
	}

	if request.CacheKey != "" {
		request.Report.Drop(request.Paths.CacheKey)
	}

	return nil
}

// thinking sets how much to think and the shape of the answer.
func (encode *encoder) thinking() humane.Error {
	request := encode.request

	if request.Format.Kind == ir.FormatObject {
		return ir.Unsupported("JSON mode without a schema (`json_object`)")
	}

	effort, effortErr := encode.effort()
	if effortErr != nil {
		return effortErr
	}

	encode.thinkingMode()

	if effort == "" && request.Format.Kind == "" {
		return nil
	}

	encode.Key("output_config")
	encode.Object()

	if effort != "" {
		encode.Text("effort", string(effort))
	}

	if request.Format.Kind == ir.FormatSchema {
		encode.Key("format")
		encode.Object()
		encode.Text("type", string(ir.FormatSchema))
		encode.RawField("schema", ir.ObjectSchema(request.Format.Schema))
		encode.EndObject()
	}

	encode.EndObject()

	return nil
}

// thinkingMode turns thinking on. Models before version 5 don't think unless
// they are asked to, and the newer ones do it anyway.
func (encode *encoder) thinkingMode() {
	request := encode.request
	if !encode.traits.adaptive {
		if request.Summary {
			request.Report.Drop(request.Paths.Summary)
		}

		return
	}

	if request.Effort == ir.EffortNone || (request.Effort == "" && !request.Summary) {
		return
	}

	encode.Key("thinking")
	encode.Object()
	encode.Text("type", "adaptive")

	if request.Summary {
		encode.Text("display", "summarized")
	}

	encode.EndObject()
}

// effort maps OpenAI's levels to Claude's.
func (encode *encoder) effort() (ir.Effort, humane.Error) {
	request := encode.request
	if request.Effort == "" {
		return "", nil
	}

	if !encode.traits.adaptive {
		request.Report.Drop(request.Paths.Effort)

		return "", nil
	}

	switch request.Effort {
	case ir.EffortNone:
		// The newest models can't turn thinking off.
		request.Report.Drop(request.Paths.Effort)

		return ir.EffortLow, nil
	case ir.EffortMinimal:
		return ir.EffortLow, nil
	case ir.EffortXHigh:
		if !encode.traits.xhigh {
			request.Report.Drop(request.Paths.Effort)

			return ir.EffortHigh, nil
		}

		return ir.EffortXHigh, nil
	case ir.EffortLow, ir.EffortMedium, ir.EffortHigh, ir.EffortMax:
		return request.Effort, nil
	default:
		return "", ir.Invalid(request.Paths.Effort, "one of none, minimal, low, medium, high, xhigh and max")
	}
}

func (encode *encoder) tools() humane.Error {
	tools := encode.request.Tools
	if len(tools) == 0 {
		return nil
	}

	encode.Key("tools")
	encode.Array()

	for index, tool := range tools {
		encode.Object()
		encode.tool(tool)

		if encode.options.Cache && index == len(tools)-1 {
			encode.marker()
		}

		encode.EndObject()
	}

	encode.EndArray()

	return nil
}

func (encode *encoder) tool(tool ir.Tool) {
	if tool.Kind == ir.ToolWebSearch {
		// The version that every model and every platform with web search has.
		encode.Text("type", "web_search_20250305")
		encode.Text("name", webSearch)

		if tool.Domains != "" {
			encode.RawField("allowed_domains", tool.Domains)
		}

		if tool.Location != "" {
			encode.RawField("user_location", tool.Location)
		}

		return
	}

	tool = ir.FunctionTool(tool)
	encode.Text("name", tool.Name.Flat(nameLimit))

	if tool.Description != "" {
		encode.Text("description", tool.Description)
	}

	encode.RawField("input_schema", ir.ObjectSchema(tool.Schema))

	if tool.Strict {
		encode.Flag("strict", true)
	}
}

func (encode *encoder) choice() humane.Error {
	choice := encode.request.Choice
	if choice.Mode == "" && choice.Single {
		choice.Mode = ir.ChoiceAuto
	}

	forced := choice.Mode == ir.ChoiceRequired || choice.Mode == ir.ChoiceTool
	if forced && !encode.traits.forcedChoice {
		return ir.Unsupported("a forced tool call (`tool_choice`)")
	}

	if choice.Mode == "" || len(encode.request.Tools) == 0 {
		return nil
	}

	kinds := map[ir.ChoiceMode]string{ir.ChoiceAuto: "auto", ir.ChoiceNone: "none", ir.ChoiceRequired: "any", ir.ChoiceTool: "tool"}

	encode.Key("tool_choice")
	encode.Object()
	encode.Text("type", kinds[choice.Mode])

	if choice.Mode == ir.ChoiceTool {
		encode.Text("name", choice.Name.Flat(nameLimit))
	}

	if choice.Single && choice.Mode != ir.ChoiceNone {
		encode.Flag("disable_parallel_tool_use", true)
	}

	encode.EndObject()

	return nil
}

func (encode *encoder) conversation() humane.Error {
	system, turns := arrange(encode.request, encode.traits.systemTurns)

	if len(system) > 0 {
		encode.Key("system")
		encode.Array()

		for index, text := range system {
			encode.Object()
			encode.Text("type", typeText)
			encode.Text("text", text)

			if encode.options.Cache && index == len(system)-1 {
				encode.marker()
			}

			encode.EndObject()
		}

		encode.EndArray()
	}

	encode.Key("messages")
	encode.Array()

	marked := encode.markedTurns(turns)
	for index, current := range turns {
		if problem := encode.turn(current, marked[index]); problem != nil {
			return problem
		}
	}

	encode.EndArray()

	return nil
}

// markedTurns picks the last two user turns. The last one is written to the
// cache for the next request, and the one before was written by the previous
// request. Together with the tools and the system prompt that makes four
// markers, which is the most Claude allows.
func (encode *encoder) markedTurns(turns []turn) map[int]bool {
	const perConversation = 2

	marked := map[int]bool{}

	for index := len(turns) - 1; encode.options.Cache && index >= 0 && len(marked) < perConversation; index-- {
		if turns[index].role == ir.RoleUser {
			marked[index] = true
		}
	}

	return marked
}

// marker asks Claude to cache everything up to here for five minutes.
func (encode *encoder) marker() {
	encode.RawField("cache_control", `{"type":"ephemeral"}`)
}

// trimBrackets returns the entries of a JSON list, or a single value.
func trimBrackets(raw string) string {
	if inner, isList := strings.CutPrefix(strings.TrimSpace(raw), "["); isList {
		return strings.TrimSuffix(inner, "]")
	}

	return raw
}
