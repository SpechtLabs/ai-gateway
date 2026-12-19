package anthropic

import (
	"encoding/base64"
	"fmt"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/translate/ir"
)

func (encode *encoder) turn(current turn, marked bool) humane.Error {
	blocks := current.blocks
	if current.role == ir.RoleAssistant {
		blocks = encode.readable(blocks)
	}

	if len(blocks) == 0 {
		return nil
	}

	encode.Object()
	encode.Text("role", string(current.role))
	encode.Key("content")
	encode.Array()

	for index, block := range blocks {
		if problem := encode.block(block, marked && index == len(blocks)-1); problem != nil {
			return problem
		}
	}

	encode.EndArray()
	encode.EndObject()

	return nil
}

// readable leaves out reasoning that Claude can't read. It also leaves out
// thinking with nothing after it, which an interrupted turn leaves behind and
// Claude refuses.
func (encode *encoder) readable(blocks []ir.Block) []ir.Block {
	request := encode.request
	kept := make([]ir.Block, 0, len(blocks))

	for _, block := range blocks {
		if block.Reasoning == nil || block.Reasoning.Claude != "" {
			kept = append(kept, block)

			continue
		}

		if block.Kind == ir.KindSearch {
			request.Report.Drop(request.Paths.Search)
		} else {
			request.Report.Drop(request.Paths.Reasoning)
		}
	}

	for len(kept) > 0 && kept[len(kept)-1].Kind == ir.KindReasoning {
		request.Report.Drop(request.Paths.Reasoning)

		kept = kept[:len(kept)-1]
	}

	return kept
}

func (encode *encoder) block(block ir.Block, marked bool) humane.Error {
	if block.Reasoning != nil {
		encode.Raw(trimBrackets(block.Reasoning.Claude))

		return nil
	}

	encode.Object()

	if problem := encode.fields(block); problem != nil {
		return problem
	}

	if marked {
		encode.marker()
	}

	encode.EndObject()

	return nil
}

func (encode *encoder) fields(block ir.Block) humane.Error {
	switch block.Kind {
	case ir.KindImage:
		encode.Text("type", typeImage)
		encode.source(*block.Media)

		if detail := block.Media.Detail; detail != "" && detail != "auto" {
			encode.request.Report.Drop(encode.request.Paths.Detail)
		}
	case ir.KindDocument:
		return encode.document(*block.Media)
	case ir.KindCall:
		encode.Text("type", typeToolUse)
		encode.Text("id", block.Call.ID)
		encode.Text("name", block.Call.Name.Flat(nameLimit))
		encode.RawField("input", ir.FunctionInput(*block.Call))
	case ir.KindResult:
		return encode.result(*block.Result)
	case ir.KindText, ir.KindRefusal, ir.KindReasoning, ir.KindSearch:
		encode.Text("type", typeText)
		encode.Text("text", block.Text)
	}

	return nil
}

func (encode *encoder) result(result ir.Result) humane.Error {
	encode.Text("type", typeToolResult)
	encode.Text("tool_use_id", result.CallID)

	if result.Failed {
		encode.Flag("is_error", true)
	}

	encode.Key("content")
	encode.Array()

	for _, block := range result.Blocks {
		if block.Kind == ir.KindText && strings.TrimSpace(block.Text) == "" {
			continue
		}

		if problem := encode.block(block, false); problem != nil {
			return problem
		}
	}

	encode.EndArray()

	return nil
}

func (encode *encoder) source(media ir.Media) {
	encode.Key("source")
	encode.Object()

	if media.URL != "" {
		encode.Text("type", typeURL)
		encode.Text("url", media.URL)
	} else {
		encode.Text("type", typeBase64)
		encode.Text("media_type", media.Type)
		encode.Text("data", media.Data)
	}

	encode.EndObject()
}

// document writes a PDF or a text file. Claude reads no other files.
func (encode *encoder) document(media ir.Media) humane.Error {
	encode.Text("type", typeDocument)

	isText := strings.HasPrefix(media.Type, "text/") || media.Type == "application/json"

	switch {
	case media.URL != "" || media.Type == "application/pdf":
		encode.source(media)
	case isText:
		content, decodeErr := base64.StdEncoding.DecodeString(media.Data)
		if decodeErr != nil {
			return humane.Wrap(decodeErr, "A file in the conversation is not valid base64.", "Attach the file again.")
		}

		encode.Key("source")
		encode.Object()
		encode.Text("type", typeText)
		encode.Text("media_type", "text/plain")
		encode.Text("data", string(content))
		encode.EndObject()
	default:
		return ir.Unsupported(fmt.Sprintf("files of type %q", media.Type))
	}

	if media.Name != "" {
		encode.Text("title", media.Name)
	}

	return nil
}
