package responses

import (
	"fmt"
	"slices"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/translate/ir"
)

const toolPath = "tools[]"

// topTool reads a tool outside of a namespace.
func (decode *decoder) topTool(tool gjson.Result) humane.Error {
	if tool.Get("type").String() != "namespace" {
		return decode.tool(tool, "")
	}

	namespace := tool.Get("name").String()
	decode.report.DropUnknown(toolPath, tool, "type", "name", "description", "tools")

	first := len(decode.request.Tools)

	problem := ir.Each(tool.Get("tools"), func(member gjson.Result) humane.Error {
		return decode.tool(member, namespace)
	})

	// Other formats have no namespaces, so the first tool says what is true
	// for all of them. For an MCP server these are its instructions.
	if about := tool.Get("description").String(); about != "" && len(decode.request.Tools) > first {
		member := &decode.request.Tools[first]
		member.Description = strings.TrimSpace(member.Description + "\n\nAbout all tools of " + namespace + ": " + about)
	}

	return problem
}

func (decode *decoder) tool(tool gjson.Result, namespace string) humane.Error {
	decoded := ir.Tool{
		Name:        ir.ToolName{Namespace: namespace, Name: tool.Get("name").String()},
		Description: tool.Get("description").String(),
	}

	switch kind := tool.Get("type").String(); kind {
	case "function":
		decode.report.DropUnknown(toolPath, tool, "type", "name", "description", "parameters", "strict")

		decoded.Kind, decoded.Strict = ir.ToolFunction, tool.Get("strict").Bool()
		decoded.Schema, decoded.Plaintext = ir.PlainSchema(tool.Get("parameters").Raw)

		if decoded.Plaintext {
			decode.report.Drop(toolPath + ".parameters.encrypted")
		}
	case "custom":
		decode.report.DropUnknown(toolPath, tool, "type", "name", "description", "format")

		decoded.Kind = ir.ToolCustom
		decoded.Syntax, decoded.Grammar = tool.Get("format.syntax").String(), tool.Get("format.definition").String()
	case typeLocalShell:
		decoded.Kind, decoded.Name = ir.ToolLocalShell, ir.ToolName{Name: typeLocalShell}
	case typeToolSearch:
		if !byClient(tool) {
			// The provider would search among the tools itself. Here every
			// tool is offered from the start, so nothing is lost but the
			// search.
			decode.report.Drop(toolPath + "." + typeToolSearch)

			return nil
		}

		decode.report.DropUnknown(toolPath, tool, "type", "execution", "description", "parameters")

		decoded.Kind, decoded.Name = ir.ToolSearch, ir.ToolName{Name: typeToolSearch}
		decoded.Schema = present(tool.Get("parameters"))
	default:
		if !strings.HasPrefix(kind, webSearch) {
			return ir.Unsupported(fmt.Sprintf("the tool type %q", kind))
		}

		decode.report.DropUnknown(toolPath, tool, "type", "filters", "user_location")
		decode.report.DropUnknown(toolPath+".filters", tool.Get("filters"), "allowed_domains")

		decoded.Kind, decoded.Name = ir.ToolWebSearch, ir.ToolName{Name: webSearch}
		decoded.Domains = present(tool.Get("filters.allowed_domains"))
		decoded.Location = present(tool.Get("user_location"))
	}

	decode.request.Tools = append(decode.request.Tools, decoded)

	return nil
}

// byClient reports whether the client runs a tool search, which Codex
// says with `execution: client`. The other kind runs at OpenAI.
func byClient(value gjson.Result) bool {
	return value.Get("execution").String() == "client"
}

// offer adds a tool that a search found, once. Codex repeats what it found
// in every request, and a provider refuses two tools of one name.
func (decode *decoder) offer(tool gjson.Result) humane.Error {
	before := len(decode.request.Tools)

	if problem := decode.topTool(tool); problem != nil {
		return problem
	}

	added := decode.request.Tools[before:]
	decode.request.Tools = decode.request.Tools[:before]

	for _, found := range added {
		decode.found = append(decode.found, found.Name.Flat(flatLimit))

		if !slices.ContainsFunc(decode.request.Tools, func(known ir.Tool) bool { return known.Name == found.Name }) {
			decode.request.Tools = append(decode.request.Tools, found)
		}
	}

	return nil
}

// flatLimit is the longest name of a tool at any provider. The model reads
// the names in the result of a search.
const flatLimit = 64

func present(value gjson.Result) string {
	if !ir.Present(value) {
		return ""
	}

	return value.Raw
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
	if kind != string(ir.ToolFunction) && kind != string(ir.ToolCustom) {
		return ir.Unsupported(fmt.Sprintf("the tool choice %q", kind))
	}

	choice.Mode, choice.Kind = ir.ChoiceTool, ir.ToolKind(kind)
	choice.Name = ir.ToolName{Namespace: value.Get("namespace").String(), Name: value.Get("name").String()}

	return nil
}
