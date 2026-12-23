package chat

import (
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/translate/ir"
)

func (encode *encoder) conversation() humane.Error {
	encode.Key("messages")
	encode.Array()

	// Claude Code sends its system prompt in several blocks. The chat
	// templates of many open models take one system message, at the start,
	// and refuse a second.
	if len(encode.request.System) > 0 {
		encode.text("system", strings.Join(encode.request.System, "\n\n"))
	}

	messages := encode.request.Messages
	for start := 0; start < len(messages); {
		end := start + 1
		for end < len(messages) && (messages[end].Role == ir.RoleAssistant) == (messages[start].Role == ir.RoleAssistant) {
			end++
		}

		if messages[start].Role == ir.RoleAssistant {
			encode.answer(messages[start:end])
		} else if problem := encode.turn(messages[start:end]); problem != nil {
			return problem
		}

		start = end
	}

	encode.EndArray()

	return nil
}

func (encode *encoder) text(role, content string) {
	encode.Object()
	encode.Text("role", role)
	encode.Text("content", content)
	encode.EndObject()
}

// answer writes everything the model said in a row as one message, because
// the tool results have to follow the message with all calls.
func (encode *encoder) answer(messages []ir.Message) {
	texts, thoughts, field, calls := encode.said(messages)

	if len(texts) == 0 && len(calls) == 0 {
		if len(thoughts) > 0 {
			// An interrupted turn leaves this behind.
			encode.request.Report.Drop(encode.request.Paths.Reasoning)
		}

		return
	}

	encode.Object()
	encode.Text("role", "assistant")

	if len(texts) > 0 {
		encode.Text("content", strings.Join(texts, "\n\n"))
	} else {
		encode.RawField("content", "null")
	}

	if len(thoughts) > 0 {
		encode.Text(field, strings.Join(thoughts, "\n\n"))
	}

	if len(calls) > 0 {
		encode.Key("tool_calls")
		encode.Array()

		for _, call := range calls {
			encode.call(*call)
		}

		encode.EndArray()
	}

	encode.EndObject()
}

// said sorts what the model wrote in a row. The field is where it had its
// reasoning.
func (encode *encoder) said(messages []ir.Message) (texts, thoughts []string, field string, calls []*ir.Call) {
	for _, message := range messages {
		for _, block := range message.Blocks {
			switch {
			case block.Kind == ir.KindCall:
				calls = append(calls, block.Call)
			case block.Kind == ir.KindSearch:
				encode.request.Report.Drop(encode.request.Paths.Search)
			case block.Kind != ir.KindReasoning:
				texts = append(texts, block.Text)
			case block.Reasoning.Chat != "":
				field = block.Reasoning.Chat
				thoughts = append(thoughts, block.Reasoning.Summary...)
			default:
				encode.request.Report.Drop(encode.request.Paths.Reasoning)
			}
		}
	}

	return texts, thoughts, field, calls
}

func (encode *encoder) call(call ir.Call) {
	encode.Object()
	encode.Text("id", call.ID)
	encode.Text("type", typeFunction)
	encode.Key(typeFunction)
	encode.Object()
	encode.Text("name", call.Name.Flat(nameLimit))
	encode.Text("arguments", ir.FunctionInput(call))
	encode.EndObject()
	encode.EndObject()
}

// turn writes what came between two answers: the tool results first, then
// the files in them, then the rest in its order.
func (encode *encoder) turn(messages []ir.Message) humane.Error {
	var files []ir.Block

	others := make([][]ir.Block, len(messages))

	for index, message := range messages {
		for _, block := range message.Blocks {
			if block.Result != nil {
				files = append(files, encode.result(*block.Result)...)
			} else {
				others[index] = append(others[index], block)
			}
		}
	}

	if problem := encode.parts("user", files); problem != nil {
		return problem
	}

	for index, message := range messages {
		role := "user"
		if message.Role == ir.RoleSystem {
			role = "system"
		}

		if problem := encode.parts(role, others[index]); problem != nil {
			return problem
		}
	}

	return nil
}

// result writes a tool message, which can only hold text. It returns the
// files with a line that says where they belong.
func (encode *encoder) result(result ir.Result) []ir.Block {
	var (
		texts []string
		files []ir.Block
	)

	for _, block := range result.Marked() {
		if block.Media == nil {
			texts = append(texts, block.Text)

			continue
		}

		if len(files) == 0 {
			texts = append(texts, "The files of this result are in the next user message.")
			files = append(files, ir.Block{Kind: ir.KindText, Text: "Files from the result of the tool call " + result.CallID + ":"})
		}

		files = append(files, block)
	}

	encode.Object()
	encode.Text("role", "tool")
	encode.Text("tool_call_id", result.CallID)
	encode.Text("content", strings.Join(texts, "\n"))
	encode.EndObject()

	return files
}

func (encode *encoder) parts(role string, blocks []ir.Block) humane.Error {
	if len(blocks) == 0 {
		return nil
	}

	if len(blocks) == 1 && blocks[0].Media == nil {
		encode.text(role, blocks[0].Text)

		return nil
	}

	encode.Object()
	encode.Text("role", role)
	encode.Key("content")
	encode.Array()

	for _, block := range blocks {
		if problem := encode.part(block); problem != nil {
			return problem
		}
	}

	encode.EndArray()
	encode.EndObject()

	return nil
}

func (encode *encoder) part(block ir.Block) humane.Error {
	encode.Object()

	switch block.Kind {
	case ir.KindImage:
		encode.Text("type", typeImageURL)
		encode.Key(typeImageURL)
		encode.Object()
		encode.Text("url", block.Media.Address())

		if block.Media.Detail != "" {
			encode.Text("detail", block.Media.Detail)
		}

		encode.EndObject()
	case ir.KindDocument:
		if block.Media.URL != "" {
			return ir.Unsupported("documents by URL")
		}

		encode.Text("type", typeFile)
		encode.Key(typeFile)
		encode.Object()
		encode.Text("filename", block.Media.FileName())
		encode.Text("file_data", block.Media.Address())
		encode.EndObject()
	case ir.KindText, ir.KindRefusal, ir.KindCall, ir.KindResult, ir.KindReasoning, ir.KindSearch:
		encode.Text("type", typeText)
		encode.Text("text", block.Text)
	}

	encode.EndObject()

	return nil
}
