package responses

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

// EncodeRequest writes a request to an OpenAI model. The origins are needed
// to read the answer.
func EncodeRequest(request *ir.Request, model string) ([]byte, ir.Origins, humane.Error) {
	const overhead = 4096

	encode := &encoder{Writer: wire.NewWriter(request.Size() + overhead), request: request}

	origins, flattenErr := ir.Flatten(request.Tools, nameLimit)
	if flattenErr != nil {
		return nil, nil, flattenErr
	}

	if len(request.Stop) > 0 {
		return nil, nil, ir.Unsupported("stop sequences")
	}

	encode.Object()
	encode.Text("model", model)
	encode.Flag("stream", request.Stream)
	// The gateway never lets a provider keep answers. The encrypted reasoning
	// replaces what the provider would otherwise look up.
	encode.Flag("store", false)
	encode.RawField("include", `["reasoning.encrypted_content"]`)
	encode.settings()
	encode.text()

	if problem := encode.tools(); problem != nil {
		return nil, nil, problem
	}

	encode.choice()
	encode.Key("input")
	encode.Array()

	for _, text := range request.System {
		encode.message("developer", []ir.Block{{Kind: ir.KindText, Text: text}})
	}

	for _, message := range request.Messages {
		encode.turn(message)
	}

	encode.EndArray()
	encode.EndObject()

	return encode.Bytes(), origins, nil
}

func (encode *encoder) settings() {
	request := encode.request

	if request.MaxOutput > 0 {
		encode.Number("max_output_tokens", request.MaxOutput)
	}

	if request.Temperature != "" {
		encode.RawField("temperature", request.Temperature)
	}

	if request.TopP != "" {
		encode.RawField("top_p", request.TopP)
	}

	if request.CacheKey != "" {
		encode.Text("prompt_cache_key", request.CacheKey)
	}

	if request.Effort != "" {
		encode.Key("reasoning")
		encode.Object()
		encode.Text("effort", string(request.Effort))
		encode.EndObject()
	}

	if request.Summary {
		// Messages has no place for a summary that isn't signed by Claude.
		request.Report.Drop(request.Paths.Summary)
	}
}

func (encode *encoder) text() {
	format := encode.request.Format
	if format.Kind == "" && encode.request.Verbosity == "" {
		return
	}

	encode.Key("text")
	encode.Object()

	if encode.request.Verbosity != "" {
		encode.Text("verbosity", encode.request.Verbosity)
	}

	if format.Kind != "" {
		encode.Key("format")
		encode.Object()
		encode.Text("type", string(format.Kind))

		if format.Kind == ir.FormatSchema {
			encode.Text("name", format.Label())
			encode.RawField("schema", ir.ObjectSchema(format.Schema))
			encode.Flag("strict", format.Strict)
		}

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
		if tool.Kind != ir.ToolFunction && tool.Kind != ir.ToolCustom {
			return ir.Unsupported("the tool type `" + string(tool.Kind) + "`")
		}

		encode.Object()
		encode.Text("type", string(tool.Kind))
		encode.Text("name", tool.Name.Flat(nameLimit))

		if tool.Description != "" {
			encode.Text("description", tool.Description)
		}

		if tool.Kind == ir.ToolFunction {
			encode.RawField("parameters", ir.ObjectSchema(tool.Schema))
			// Without this field OpenAI may enforce the schema, and refuses
			// optional parameters.
			encode.Flag("strict", tool.Strict)
		} else if tool.Grammar != "" {
			encode.Key("format")
			encode.Object()
			encode.Text("type", "grammar")
			encode.Text("syntax", tool.Syntax)
			encode.Text("definition", tool.Grammar)
			encode.EndObject()
		}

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
		encode.Text("type", string(choice.Kind))
		encode.Text("name", choice.Name.Flat(nameLimit))
		encode.EndObject()
	case ir.ChoiceAuto, ir.ChoiceNone, ir.ChoiceRequired:
		encode.Text("tool_choice", string(choice.Mode))
	}
}

// turn writes a message as items. Text and files that belong together become
// one item.
func (encode *encoder) turn(message ir.Message) {
	roles := map[ir.Role]string{ir.RoleUser: "user", ir.RoleAssistant: "assistant", ir.RoleSystem: "developer"}
	role := roles[message.Role]

	var parts []ir.Block

	for _, block := range message.Blocks {
		if block.Call == nil && block.Result == nil && block.Reasoning == nil {
			parts = append(parts, block)

			continue
		}

		encode.message(role, parts)
		parts = nil

		encode.item(block)
	}

	encode.message(role, parts)
}

func (encode *encoder) item(block ir.Block) {
	switch {
	case block.Reasoning != nil:
		if block.Reasoning.OpenAI == "" {
			encode.request.Report.Drop(encode.request.Paths.Reasoning)

			return
		}

		encode.Raw(block.Reasoning.OpenAI)
	case block.Call != nil:
		encode.call(*block.Call)
	default:
		encode.output(*block.Result)
	}
}

func (encode *encoder) call(call ir.Call) {
	encode.Object()

	if call.Kind == ir.ToolCustom {
		encode.Text("type", typeCustomCall)
		encode.Text("call_id", call.ID)
		encode.Text("name", call.Name.Flat(nameLimit))
		encode.Text("input", call.Input)
	} else {
		encode.Text("type", typeFunctionCall)
		encode.Text("call_id", call.ID)
		encode.Text("name", call.Name.Flat(nameLimit))
		encode.Text("arguments", ir.FunctionInput(call))
	}

	encode.EndObject()
}

func (encode *encoder) output(result ir.Result) {
	encode.Object()

	if result.Kind == ir.ToolCustom {
		encode.Text("type", typeCustomOutput)
	} else {
		encode.Text("type", typeFunctionOutput)
	}

	encode.Text("call_id", result.CallID)

	if text, isText := result.Text(); isText {
		encode.Text("output", text)
	} else {
		encode.Key("output")
		encode.Array()

		for _, block := range result.Marked() {
			encode.part(block, typeInputText)
		}

		encode.EndArray()
	}

	encode.EndObject()
}

func (encode *encoder) message(role string, parts []ir.Block) {
	if len(parts) == 0 {
		return
	}

	textType := typeInputText
	if role == "assistant" {
		textType = typeOutputText
	}

	encode.Object()
	encode.Text("type", typeMessage)
	encode.Text("role", role)
	encode.Key("content")
	encode.Array()

	for _, part := range parts {
		encode.part(part, textType)
	}

	encode.EndArray()
	encode.EndObject()
}

func (encode *encoder) part(block ir.Block, textType string) {
	encode.Object()

	switch block.Kind {
	case ir.KindImage:
		encode.Text("type", typeInputImage)
		encode.Text("image_url", block.Media.Address())

		if block.Media.Detail != "" {
			encode.Text("detail", block.Media.Detail)
		}
	case ir.KindDocument:
		encode.Text("type", typeInputFile)

		if block.Media.URL != "" {
			encode.Text("file_url", block.Media.URL)
		} else {
			encode.Text("filename", block.Media.FileName())
			encode.Text("file_data", block.Media.Address())
		}
	case ir.KindRefusal:
		encode.Text("type", typeRefusal)
		encode.Text("refusal", block.Text)
	case ir.KindText, ir.KindCall, ir.KindResult, ir.KindReasoning, ir.KindSearch:
		encode.Text("type", textType)
		encode.Text("text", block.Text)
	}

	encode.EndObject()
}
