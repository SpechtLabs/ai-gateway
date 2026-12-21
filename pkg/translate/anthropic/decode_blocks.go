package anthropic

import (
	"fmt"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/translate/ir"
)

const (
	blockPath  = "messages[].content[]"
	resultPath = "messages[].content[].content[]"
)

func (decode *decoder) message(value gjson.Result) humane.Error {
	role := ir.Role(value.Get("role").String())
	if role != ir.RoleUser && role != ir.RoleAssistant && role != ir.RoleSystem {
		return ir.Invalid("messages[].role", "`user`, `assistant` or `system`")
	}

	// A system message can change the effort from its position on. OpenAI has
	// one effort for the whole request, so the last one counts.
	if effort := value.Get("output_config.effort"); effort.Type == gjson.String {
		decode.turnEffort = ir.Effort(effort.String())
	}

	decode.report.DropUnknown("messages[]", value, "role", "content", "output_config")

	blocks, problem := decode.content(value.Get("content"), blockPath)
	if problem != nil {
		return problem
	}

	if len(blocks) > 0 {
		decode.request.Messages = append(decode.request.Messages, ir.Message{Role: role, Blocks: blocks})
	}

	return nil
}

// content reads a string or a list of blocks.
func (decode *decoder) content(value gjson.Result, path string) ([]ir.Block, humane.Error) {
	if value.Type == gjson.String {
		if value.String() == "" {
			return nil, nil
		}

		return []ir.Block{{Kind: ir.KindText, Text: value.String()}}, nil
	}

	var blocks []ir.Block

	problem := ir.Each(value, func(entry gjson.Result) humane.Error {
		decoded, blockErr := decode.block(entry, path)
		blocks = append(blocks, decoded...)

		return blockErr
	})

	return blocks, problem
}

// block reads one block. Some become more than one.
func (decode *decoder) block(block gjson.Result, path string) ([]ir.Block, humane.Error) {
	switch kind := block.Get("type").String(); kind {
	case typeText:
		decode.report.DropUnknown(path, block, "type", "text")

		return []ir.Block{{Kind: ir.KindText, Text: block.Get("text").String()}}, nil
	case typeImage:
		decode.report.DropUnknown(path, block, "type", "source")

		media, problem := source(block.Get("source"))

		return []ir.Block{{Kind: ir.KindImage, Media: media}}, problem
	case typeDocument:
		return decode.document(block, path)
	case "search_result":
		return decode.searchResult(block, path)
	case "tool_reference":
		// The client's tool search found this tool. All tools are offered from
		// the start here, so the model only has to know that it can go on.
		decode.report.DropUnknown(path, block, "type", "tool_name")

		return []ir.Block{{Kind: ir.KindText, Text: "The tool " + block.Get("tool_name").String() + " is available."}}, nil
	case typeToolUse:
		decode.report.DropUnknown(path, block, "type", "id", "name", "input")

		return []ir.Block{{Kind: ir.KindCall, Call: &ir.Call{
			ID: ir.CallID(block.Get("id").String()), Kind: ir.ToolFunction,
			Name: ir.ToolName{Name: block.Get("name").String()}, Input: block.Get("input").Raw,
		}}}, nil
	case typeToolResult:
		return decode.result(block, path)
	case typeThinking:
		reasoning := &ir.Reasoning{Claude: block.Raw}
		if field, ours := ir.UnpackField(block.Get("signature").String()); ours {
			reasoning = &ir.Reasoning{Chat: field, Summary: []string{block.Get("thinking").String()}}
		}

		return []ir.Block{{Kind: ir.KindReasoning, Reasoning: reasoning}}, nil
	case typeRedactedThinking:
		return []ir.Block{{Kind: ir.KindReasoning, Reasoning: unpack(block)}}, nil
	default:
		// The advice was for the turn it was given in, and what the model
		// made of it is in its answer.
		if strings.HasPrefix(kind, advisorTool) || (kind == "server_tool_use" && block.Get("name").String() == "advisor") {
			decode.report.Drop(path + "." + kind)

			return nil, nil
		}

		return nil, ir.Unsupported(fmt.Sprintf("content blocks of type %q", kind))
	}
}

// unpack finds an OpenAI reasoning item inside a redacted block.
func unpack(block gjson.Result) *ir.Reasoning {
	if item, ours := ir.Unpack(ir.OpenAIPrefix, block.Get("data").String()); ours {
		return &ir.Reasoning{OpenAI: item}
	}

	return &ir.Reasoning{Claude: block.Raw}
}

func (decode *decoder) result(block gjson.Result, path string) ([]ir.Block, humane.Error) {
	decode.report.DropUnknown(path, block, "type", "tool_use_id", "content", "is_error")

	blocks, problem := decode.content(block.Get("content"), resultPath)
	if problem != nil {
		return nil, problem
	}

	return []ir.Block{{Kind: ir.KindResult, Result: &ir.Result{
		CallID: ir.CallID(block.Get("tool_use_id").String()), Kind: ir.ToolFunction,
		Failed: block.Get("is_error").Bool(), Blocks: blocks,
	}}}, nil
}

func (decode *decoder) document(block gjson.Result, path string) ([]ir.Block, humane.Error) {
	if block.Get("citations.enabled").Bool() {
		return nil, ir.Unsupported("citations of documents")
	}

	decode.report.DropUnknown(path, block, "type", "source", "title", "context", "citations")

	var blocks []ir.Block

	if context := block.Get("context").String(); context != "" {
		blocks = append(blocks, ir.Block{Kind: ir.KindText, Text: context})
	}

	title, origin := block.Get("title").String(), block.Get("source")

	switch origin.Get("type").String() {
	case typeText:
		return append(blocks, titled(title, origin.Get("data").String())), nil
	case "content":
		inner, problem := decode.content(origin.Get("content"), path+".source.content[]")
		if title != "" {
			blocks = append(blocks, ir.Block{Kind: ir.KindText, Text: title})
		}

		return append(blocks, inner...), problem
	default:
		media, problem := source(origin)
		if problem != nil {
			return nil, problem
		}

		media.Name = title

		return append(blocks, ir.Block{Kind: ir.KindDocument, Media: media}), nil
	}
}

// searchResult turns a search hit of the client into text.
func (decode *decoder) searchResult(block gjson.Result, path string) ([]ir.Block, humane.Error) {
	if block.Get("citations.enabled").Bool() {
		return nil, ir.Unsupported("citations of search results")
	}

	decode.report.DropUnknown(path, block, "type", "title", "source", "content", "citations")

	inner, problem := decode.content(block.Get("content"), path+".content[]")
	heading := titled(block.Get("title").String(), "Source: "+block.Get("source").String())

	return append([]ir.Block{heading}, inner...), problem
}

func titled(title, text string) ir.Block {
	if title != "" {
		text = title + "\n\n" + text
	}

	return ir.Block{Kind: ir.KindText, Text: text}
}

func source(value gjson.Result) (*ir.Media, humane.Error) {
	switch kind := value.Get("type").String(); kind {
	case typeBase64:
		return &ir.Media{Type: value.Get("media_type").String(), Data: strings.TrimSpace(value.Get("data").String())}, nil
	case typeURL:
		return &ir.Media{URL: value.Get("url").String()}, nil
	default:
		// A file ID is only valid at the provider that stores the file.
		return nil, ir.Unsupported(fmt.Sprintf("a source of type %q", kind))
	}
}
