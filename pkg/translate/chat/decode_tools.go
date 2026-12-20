package chat

import (
	"fmt"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/translate/ir"
)

func (decode *decoder) tool(tool gjson.Result) humane.Error {
	kind := tool.Get("type").String()
	if kind != typeFunction && kind != typeCustom {
		return ir.Unsupported(fmt.Sprintf("the tool type %q", kind))
	}

	decode.report.DropUnknown("tools[]", tool, "type", typeFunction, typeCustom)

	body := tool.Get(kind)
	decoded := ir.Tool{
		Kind: ir.ToolKind(kind), Name: ir.ToolName{Name: body.Get("name").String()}, Description: body.Get("description").String(),
	}

	if kind == typeFunction {
		decode.report.DropUnknown("tools[].function", body, "name", "description", "parameters", "strict")

		decoded.Schema, decoded.Strict = body.Get("parameters").Raw, body.Get("strict").Bool()
	} else {
		decoded.Syntax = body.Get("format.grammar.syntax").String()
		decoded.Grammar = body.Get("format.grammar.definition").String()
	}

	decode.request.Tools = append(decode.request.Tools, decoded)

	return nil
}

func (decode *decoder) choice(value gjson.Result) humane.Error {
	choice := &decode.request.Choice

	if value.Type == gjson.String {
		// `auto`, `none` and `required` have the same names here.
		choice.Mode = ir.ChoiceMode(value.String())
		if choice.Mode != ir.ChoiceAuto && choice.Mode != ir.ChoiceNone && choice.Mode != ir.ChoiceRequired {
			return ir.Invalid("tool_choice", "`auto`, `none`, `required` or an object")
		}

		return nil
	}

	kind := value.Get("type").String()
	if kind != typeFunction && kind != typeCustom {
		return ir.Unsupported(fmt.Sprintf("the tool choice %q", kind))
	}

	choice.Mode, choice.Kind = ir.ChoiceTool, ir.ToolKind(kind)
	choice.Name.Name = value.Get(kind + ".name").String()

	return nil
}
