package responses

import (
	"fmt"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/translate/ir"
)

const (
	itemPath   = "input[]"
	partPath   = "input[].content[]"
	outputPath = "input[].output[]"
)

// lostMessage replaces a text that another provider has encrypted. Failing
// instead would block the conversation for good, because the client sends the
// item again with every request.
const lostMessage = "[This part was encrypted by another provider and could not be read. Ask for it again if you need it.]"

func (decode *decoder) input(value gjson.Result) humane.Error {
	if value.Type == gjson.String {
		decode.add(ir.RoleUser, ir.Block{Kind: ir.KindText, Text: value.String()})

		return nil
	}

	return ir.Each(value, decode.item)
}

func (decode *decoder) add(role ir.Role, blocks ...ir.Block) {
	if len(blocks) > 0 {
		decode.request.Messages = append(decode.request.Messages, ir.Message{Role: role, Blocks: blocks})
	}
}

func (decode *decoder) item(item gjson.Result) humane.Error {
	switch kind := item.Get("type").String(); kind {
	case typeMessage, "":
		return decode.message(item)
	case "agent_message":
		return decode.agentMessage(item)
	case typeReasoning:
		decode.reasoningItem(item)
	case typeFunctionCall, typeCustomCall, typeLocalShellCall:
		return decode.call(kind, item)
	case typeFunctionOutput, typeCustomOutput, typeLocalShellOutput:
		return decode.output(kind, item)
	case typeWebSearchCall:
		if decode.searches > 0 {
			decode.searches--

			return nil
		}

		decode.add(ir.RoleAssistant, ir.Block{Kind: ir.KindSearch, Reasoning: &ir.Reasoning{}})
	case typeToolSearchCall:
		return decode.searchCall(item)
	case typeToolSearchOutput:
		return decode.searchOutput(item)
	case "additional_tools":
		return ir.Each(item.Get("tools"), decode.topTool)
	case "configuration_update":
		return decode.configuration(item)
	default:
		// A compaction item is the only copy of the earlier conversation, so
		// it can't be left out either.
		return ir.Unsupported(fmt.Sprintf("conversation items of type %q", kind))
	}

	return nil
}

// configuration changes the effort from its position on. The other formats
// have one effort for the whole request, so the last one counts.
func (decode *decoder) configuration(item gjson.Result) humane.Error {
	return ir.Walk(item, func(name string, value gjson.Result) humane.Error {
		switch name {
		case "type", "id":
		case "reasoning":
			if effort := value.Get("effort"); ir.Present(effort) {
				decode.turnEffort = ir.Effort(effort.String())
			}
		default:
			return ir.Unsupported(fmt.Sprintf("the field %q in a configuration update", name))
		}

		return nil
	})
}

func (decode *decoder) message(item gjson.Result) humane.Error {
	roles := map[string]ir.Role{"user": ir.RoleUser, "assistant": ir.RoleAssistant, "system": ir.RoleSystem, "developer": ir.RoleSystem}

	role, known := roles[item.Get("role").String()]
	if !known {
		return ir.Invalid("input[].role", "`user`, `assistant`, `developer` or `system`")
	}

	decode.report.DropUnknown(itemPath, item, "type", "role", "content", "id", "status")

	blocks, problem := decode.parts(item.Get("content"), partPath)
	decode.add(role, blocks...)

	return problem
}

// agentMessage is a message between Codex's agents. Other models get it as
// text with the sender in front.
func (decode *decoder) agentMessage(item gjson.Result) humane.Error {
	decode.report.DropUnknown(itemPath, item, "type", "id", "author", "recipient", "content")

	blocks, problem := decode.parts(item.Get("content"), partPath)

	heading := ir.Block{Kind: ir.KindText, Text: fmt.Sprintf("Message from agent %s to agent %s:",
		item.Get("author").String(), item.Get("recipient").String())}
	decode.add(ir.RoleUser, append([]ir.Block{heading}, blocks...)...)

	return problem
}

func (decode *decoder) reasoningItem(item gjson.Result) {
	packed := item.Get(fieldEncryptedContent).String()

	if field, ours := ir.UnpackField(packed); ours {
		reasoning := &ir.Reasoning{Chat: field}
		for _, part := range item.Get("summary").Array() {
			reasoning.Summary = append(reasoning.Summary, part.Get("text").String())
		}

		decode.add(ir.RoleAssistant, ir.Block{Kind: ir.KindReasoning, Reasoning: reasoning})

		return
	}

	raw, ours := ir.Unpack(ir.ClaudePrefix, packed)
	if !ours {
		decode.add(ir.RoleAssistant, ir.Block{Kind: ir.KindReasoning, Reasoning: &ir.Reasoning{OpenAI: item.Raw}})

		return
	}

	kind := ir.KindReasoning
	if first := gjson.Parse(raw); first.IsArray() {
		// Only searches are packed as a list.
		kind = ir.KindSearch
		decode.searches++
	}

	decode.add(ir.RoleAssistant, ir.Block{Kind: kind, Reasoning: &ir.Reasoning{Claude: raw}})
}

func (decode *decoder) call(kind string, item gjson.Result) humane.Error {
	id := item.Get("call_id")
	if !ir.Present(id) {
		// Older versions of the local shell only have this one.
		id = item.Get("id")
	}

	call := &ir.Call{
		ID:   ir.CallID(id.String()),
		Name: ir.ToolName{Namespace: item.Get("namespace").String(), Name: item.Get("name").String()},
	}
	known := []string{"type", "id", "call_id", "status", "name", "namespace"}

	switch kind {
	case typeCustomCall:
		call.Kind, call.Input = ir.ToolCustom, item.Get("input").String()
		known = append(known, "input")
	case typeLocalShellCall:
		call.Kind, call.Name.Name = ir.ToolLocalShell, typeLocalShell
		call.Input = withoutType(item.Get("action"))
		known = append(known, "action")
	default:
		call.Kind, call.Input = ir.ToolFunction, item.Get("arguments").String()
		known = append(known, "arguments")
	}

	decode.report.DropUnknown(itemPath, item, known...)
	decode.add(ir.RoleAssistant, ir.Block{Kind: ir.KindCall, Call: call})

	return nil
}

// searchCall reads the model's request for more tools. For another
// provider it is a call of a function like any other.
//
// A search that ran at OpenAI has no part in the conversation of another
// provider: the model there never asked. What it found still counts.
func (decode *decoder) searchCall(item gjson.Result) humane.Error {
	if !byClient(item) || !ir.Present(item.Get("call_id")) {
		decode.report.Drop(itemPath + "." + typeToolSearchCall)

		return nil
	}

	decode.report.DropUnknown(itemPath, item, "type", "id", "call_id", "status", "execution", "arguments")

	input := item.Get("arguments")
	call := &ir.Call{ID: ir.CallID(item.Get("call_id").String()), Kind: ir.ToolSearch, Name: ir.ToolName{Name: typeToolSearch}, Input: input.Raw}

	// Function calls carry their arguments as text, and Codex has sent
	// these both ways.
	if input.Type == gjson.String {
		call.Input = input.String()
	}

	decode.add(ir.RoleAssistant, ir.Block{Kind: ir.KindCall, Call: call})

	return nil
}

// searchOutput reads what a search found. The tools join the tools of the
// request, in the order they were found, and the model reads their names
// as the result of its call. The same conversation gives the same list and
// the same text each time, so the provider's cache holds until the next
// search.
func (decode *decoder) searchOutput(item gjson.Result) humane.Error {
	decode.found = decode.found[:0]

	if problem := ir.Each(item.Get("tools"), decode.offer); problem != nil {
		return problem
	}

	if !byClient(item) || !ir.Present(item.Get("call_id")) {
		decode.report.Drop(itemPath + "." + typeToolSearchOutput)

		return nil
	}

	decode.report.DropUnknown(itemPath, item, "type", "id", "call_id", "status", "execution", "tools")

	text := "No tool was found."
	if len(decode.found) > 0 {
		text = "These tools were found and can be called now: " + strings.Join(decode.found, ", ") + "."
	}

	decode.add(ir.RoleUser, ir.Block{Kind: ir.KindResult, Result: &ir.Result{
		CallID: ir.CallID(item.Get("call_id").String()), Kind: ir.ToolSearch, Blocks: []ir.Block{{Kind: ir.KindText, Text: text}},
	}})

	return nil
}

// withoutType returns the shell action as the input of a function.
func withoutType(action gjson.Result) string {
	var fields []string

	action.ForEach(func(key, value gjson.Result) bool {
		if key.String() != "type" && value.Type != gjson.Null {
			fields = append(fields, key.Raw+":"+value.Raw)
		}

		return true
	})

	return "{" + strings.Join(fields, ",") + "}"
}

func (decode *decoder) output(kind string, item gjson.Result) humane.Error {
	id := item.Get("call_id")
	if !ir.Present(id) {
		id = item.Get("id")
	}

	if !ir.Present(id) || (kind == typeFunctionOutput && !ir.Present(item.Get("call_id"))) {
		return ir.Unsupported("a tool output without a `call_id`")
	}

	kinds := map[string]ir.ToolKind{
		typeFunctionOutput: ir.ToolFunction, typeCustomOutput: ir.ToolCustom, typeLocalShellOutput: ir.ToolLocalShell,
	}

	decode.report.DropUnknown(itemPath, item, "type", "id", "call_id", "status", "name", "namespace", "output")

	blocks, problem := decode.parts(item.Get("output"), outputPath)
	decode.add(ir.RoleUser, ir.Block{Kind: ir.KindResult, Result: &ir.Result{
		CallID: ir.CallID(id.String()), Kind: kinds[kind], Blocks: blocks,
	}})

	return problem
}

// parts reads a string or a list of content parts.
func (decode *decoder) parts(value gjson.Result, path string) ([]ir.Block, humane.Error) {
	if value.Type == gjson.String {
		return []ir.Block{{Kind: ir.KindText, Text: value.String()}}, nil
	}

	var blocks []ir.Block

	problem := ir.Each(value, func(entry gjson.Result) humane.Error {
		block, partErr := decode.part(entry, path)
		blocks = append(blocks, block)

		return partErr
	})

	return blocks, problem
}

func (decode *decoder) part(part gjson.Result, path string) (ir.Block, humane.Error) {
	switch kind := part.Get("type").String(); kind {
	case typeInputText, typeOutputText, "text":
		decode.report.DropUnknown(path, part, "type", "text")

		return ir.Block{Kind: ir.KindText, Text: part.Get("text").String()}, nil
	case typeRefusal:
		return ir.Block{Kind: ir.KindRefusal, Text: part.Get("refusal").String()}, nil
	case typeInputImage:
		decode.report.DropUnknown(path, part, "type", "image_url", "detail", "file_id")

		return decode.image(part)
	case typeInputFile:
		decode.report.DropUnknown(path, part, "type", "filename", "file_data", "file_url", "file_id")

		return decode.file(part)
	case fieldEncryptedContent:
		decode.report.Drop(path + "." + fieldEncryptedContent)

		return ir.Block{Kind: ir.KindText, Text: lostMessage}, nil
	default:
		return ir.Block{}, ir.Unsupported(fmt.Sprintf("content of type %q", kind))
	}
}

func (decode *decoder) image(part gjson.Result) (ir.Block, humane.Error) {
	if ir.Present(part.Get("file_id")) {
		return ir.Block{}, ir.Unsupported("uploaded files (`file_id`)")
	}

	media := ir.MediaFromURL(part.Get("image_url").String())
	media.Detail = part.Get("detail").String()

	return ir.Block{Kind: ir.KindImage, Media: media}, nil
}

func (decode *decoder) file(part gjson.Result) (ir.Block, humane.Error) {
	if ir.Present(part.Get("file_id")) {
		return ir.Block{}, ir.Unsupported("uploaded files (`file_id`)")
	}

	address := part.Get("file_url").String()
	if data := part.Get("file_data").String(); data != "" {
		address = data
	}

	media := ir.MediaFromURL(address)
	media.Name = part.Get("filename").String()

	return ir.Block{Kind: ir.KindDocument, Media: media}, nil
}
