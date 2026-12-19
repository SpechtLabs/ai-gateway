package chat

import (
	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/translate/ir"
	"github.com/spechtlabs/ai-gateway/pkg/translate/wire"
)

// encoder writes one request.
type encoder struct {
	*wire.Writer

	request *ir.Request
}

// EncodeRequest writes a request to a model that offers Chat Completions.
// Many of them are not from OpenAI, so it only uses fields that are widely
// supported. The origins are needed to read the answer.
func EncodeRequest(request *ir.Request, model string) ([]byte, ir.Origins, humane.Error) {
	const overhead = 4096

	encode := &encoder{Writer: wire.NewWriter(request.Size() + overhead), request: request}

	origins, flattenErr := ir.Flatten(request.Tools, nameLimit)
	if flattenErr != nil {
		return nil, nil, flattenErr
	}

	encode.Object()
	encode.Text("model", model)
	encode.Flag("stream", request.Stream)

	if request.Stream {
		// Without it there is nothing to bill.
		encode.RawField("stream_options", `{"include_usage":true}`)
	}

	encode.settings()
	encode.format()

	if problem := encode.tools(); problem != nil {
		return nil, nil, problem
	}

	encode.choice()

	if problem := encode.conversation(); problem != nil {
		return nil, nil, problem
	}

	encode.EndObject()

	return encode.Bytes(), origins, nil
}

func (encode *encoder) settings() {
	request := encode.request

	if request.MaxOutput > 0 {
		encode.Number("max_completion_tokens", request.MaxOutput)
	}

	for _, field := range []struct{ name, value string }{{"temperature", request.Temperature}, {"top_p", request.TopP}} {
		if field.value != "" {
			encode.RawField(field.name, field.value)
		}
	}

	if request.Effort != "" {
		encode.Text("reasoning_effort", string(request.Effort))
	}

	if request.Verbosity != "" {
		encode.Text("verbosity", request.Verbosity)
	}

	if len(request.Stop) > 0 {
		encode.Key("stop")
		encode.Array()

		for _, stop := range request.Stop {
			encode.String(stop)
		}

		encode.EndArray()
	}

	if request.Summary {
		request.Report.Drop(request.Paths.Summary)
	}

	if request.CacheKey != "" {
		// Providers other than OpenAI may refuse a field they don't know.
		request.Report.Drop(request.Paths.CacheKey)
	}
}

func (encode *encoder) format() {
	format := encode.request.Format
	if format.Kind == "" {
		return
	}

	encode.Key("response_format")
	encode.Object()
	encode.Text("type", string(format.Kind))

	if format.Kind == ir.FormatSchema {
		encode.Key("json_schema")
		encode.Object()
		encode.Text("name", format.Label())
		encode.RawField("schema", ir.ObjectSchema(format.Schema))
		encode.Flag("strict", format.Strict)
		encode.EndObject()
	}

	encode.EndObject()
}

func (encode *encoder) tools() humane.Error {
	if len(encode.request.Tools) == 0 {
		return nil
	}

	encode.Key("tools")
	encode.Array()

	for _, tool := range encode.request.Tools {
		if tool.Kind == ir.ToolWebSearch {
			return ir.Unsupported("the provider's web search tool")
		}

		tool = ir.FunctionTool(tool)

		encode.Object()
		encode.Text("type", typeFunction)
		encode.Key(typeFunction)
		encode.Object()
		encode.Text("name", tool.Name.Flat(nameLimit))

		if tool.Description != "" {
			encode.Text("description", tool.Description)
		}

		encode.RawField("parameters", ir.ObjectSchema(tool.Schema))

		if tool.Strict {
			encode.Flag("strict", true)
		}

		encode.EndObject()
		encode.EndObject()
	}

	encode.EndArray()

	return nil
}

func (encode *encoder) choice() {
	choice := encode.request.Choice
	if len(encode.request.Tools) == 0 {
		return
	}

	if choice.Single {
		encode.Flag("parallel_tool_calls", false)
	}

	switch choice.Mode {
	case "":
	case ir.ChoiceTool:
		encode.Key("tool_choice")
		encode.Object()
		encode.Text("type", typeFunction)
		encode.Key(typeFunction)
		encode.Object()
		encode.Text("name", choice.Name.Flat(nameLimit))
		encode.EndObject()
		encode.EndObject()
	case ir.ChoiceAuto, ir.ChoiceNone, ir.ChoiceRequired:
		encode.Text("tool_choice", string(choice.Mode))
	}
}
