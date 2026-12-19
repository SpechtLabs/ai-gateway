package chat

import (
	"fmt"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/translate/ir"
)

const (
	messagePath = "messages[]"
	partPath    = "messages[].content[]"
)

func (decode *decoder) message(message gjson.Result) humane.Error {
	switch role := message.Get("role").String(); role {
	case "system", "developer":
		return decode.plain(ir.RoleSystem, message)
	case "user":
		return decode.plain(ir.RoleUser, message)
	case "assistant":
		return decode.answer(message)
	case "tool":
		return decode.result(message)
	default:
		return ir.Unsupported(fmt.Sprintf("messages with the role %q", role))
	}
}

func (decode *decoder) plain(role ir.Role, message gjson.Result) humane.Error {
	decode.report.DropUnknown(messagePath, message, "role", "content")

	blocks, problem := decode.content(message.Get("content"))
	decode.add(role, blocks)

	return problem
}

func (decode *decoder) add(role ir.Role, blocks []ir.Block) {
	if len(blocks) > 0 {
		decode.request.Messages = append(decode.request.Messages, ir.Message{Role: role, Blocks: blocks})
	}
}

func (decode *decoder) answer(message gjson.Result) humane.Error {
	for _, name := range []string{"audio", "function_call"} {
		if ir.Present(message.Get(name)) {
			return ir.Unsupported(fmt.Sprintf("messages with %q", name))
		}
	}

	decode.report.DropUnknown(messagePath, message, "role", "content", "refusal", "tool_calls")

	blocks, problem := decode.content(message.Get("content"))
	if problem != nil {
		return problem
	}

	if refusal := message.Get("refusal").String(); refusal != "" {
		blocks = append(blocks, ir.Block{Kind: ir.KindRefusal, Text: refusal})
	}

	for _, entry := range message.Get("tool_calls").Array() {
		call, callErr := callOf(entry)
		if callErr != nil {
			return callErr
		}

		decode.kinds[call.ID] = call.Kind
		blocks = append(blocks, ir.Block{Kind: ir.KindCall, Call: call})
	}

	decode.add(ir.RoleAssistant, blocks)

	return nil
}

func callOf(entry gjson.Result) (*ir.Call, humane.Error) {
	call := &ir.Call{ID: ir.CallID(entry.Get("id").String())}

	switch kind := entry.Get("type").String(); kind {
	case typeFunction, "":
		call.Kind = ir.ToolFunction
		call.Name.Name = entry.Get("function.name").String()
		call.Input = entry.Get("function.arguments").String()
	case typeCustom:
		call.Kind = ir.ToolCustom
		call.Name.Name = entry.Get("custom.name").String()
		call.Input = entry.Get("custom.input").String()
	default:
		return nil, ir.Unsupported(fmt.Sprintf("tool calls of type %q", kind))
	}

	return call, nil
}

func (decode *decoder) result(message gjson.Result) humane.Error {
	decode.report.DropUnknown(messagePath, message, "role", "content", "tool_call_id")

	id := ir.CallID(message.Get("tool_call_id").String())

	kind, known := decode.kinds[id]
	if !known {
		kind = ir.ToolFunction
	}

	blocks, problem := decode.content(message.Get("content"))
	decode.add(ir.RoleUser, []ir.Block{{Kind: ir.KindResult, Result: &ir.Result{CallID: id, Kind: kind, Blocks: blocks}}})

	return problem
}

// content reads a string or a list of parts.
func (decode *decoder) content(value gjson.Result) ([]ir.Block, humane.Error) {
	if value.Type == gjson.String {
		if value.String() == "" {
			return nil, nil
		}

		return []ir.Block{{Kind: ir.KindText, Text: value.String()}}, nil
	}

	if value.Type == gjson.Null {
		return nil, nil
	}

	var blocks []ir.Block

	problem := ir.Each(value, func(entry gjson.Result) humane.Error {
		block, partErr := decode.part(entry)
		blocks = append(blocks, block)

		return partErr
	})

	return blocks, problem
}

func (decode *decoder) part(part gjson.Result) (ir.Block, humane.Error) {
	kind := part.Get("type").String()
	decode.report.DropUnknown(partPath, part, "type", typeText, typeImageURL, typeFile, "refusal", "input_audio")

	switch kind {
	case typeText:
		return ir.Block{Kind: ir.KindText, Text: part.Get("text").String()}, nil
	case "refusal":
		return ir.Block{Kind: ir.KindRefusal, Text: part.Get("refusal").String()}, nil
	case typeImageURL:
		media := ir.MediaFromURL(part.Get("image_url.url").String())
		media.Detail = part.Get("image_url.detail").String()

		return ir.Block{Kind: ir.KindImage, Media: media}, nil
	case typeFile:
		if ir.Present(part.Get("file.file_id")) {
			return ir.Block{}, ir.Unsupported("uploaded files (`file_id`)")
		}

		media := ir.MediaFromURL(part.Get("file.file_data").String())
		media.Name = part.Get("file.filename").String()

		return ir.Block{Kind: ir.KindDocument, Media: media}, nil
	default:
		return ir.Block{}, ir.Unsupported(fmt.Sprintf("content of type %q", kind))
	}
}
