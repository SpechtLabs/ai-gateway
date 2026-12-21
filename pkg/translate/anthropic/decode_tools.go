package anthropic

import (
	"fmt"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/translate/ir"
)

func (decode *decoder) tool(tool gjson.Result) humane.Error {
	if kind := tool.Get("type").String(); kind != "" && kind != "custom" {
		// Claude Code offers the advisor with every request, whichever
		// model it is for. Only Claude has one, and it is optional.
		if strings.HasPrefix(kind, advisorTool) {
			decode.report.Drop("tools[]." + kind)

			return nil
		}

		return ir.Unsupported(fmt.Sprintf("the tool type %q", kind))
	}

	// A deferred tool is offered from the start. That costs tokens, but the
	// model can use it.
	decode.report.DropUnknown("tools[]", tool, "type", "name", "description", "input_schema", "strict")

	decode.request.Tools = append(decode.request.Tools, ir.Tool{
		Kind: ir.ToolFunction, Name: ir.ToolName{Name: tool.Get("name").String()},
		Description: tool.Get("description").String(), Schema: tool.Get("input_schema").Raw, Strict: tool.Get("strict").Bool(),
	})

	return nil
}

func (decode *decoder) choice(value gjson.Result) humane.Error {
	choice := ir.Choice{Single: value.Get("disable_parallel_tool_use").Bool()}

	switch kind := value.Get("type").String(); kind {
	case "auto":
		choice.Mode = ir.ChoiceAuto
	case "none":
		choice.Mode = ir.ChoiceNone
	case "any":
		choice.Mode = ir.ChoiceRequired
	case "tool":
		choice.Mode, choice.Kind = ir.ChoiceTool, ir.ToolFunction
		choice.Name = ir.ToolName{Name: value.Get("name").String()}
	default:
		return ir.Unsupported(fmt.Sprintf("the tool choice %q", kind))
	}

	decode.request.Choice = choice

	return nil
}
