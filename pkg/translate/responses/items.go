package responses

import (
	"strconv"
	"unicode/utf8"

	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/translate/ir"
	"github.com/spechtlabs/ai-gateway/pkg/translate/wire"
)

// The states of items and answers.
const (
	statusInProgress = "in_progress"
	statusCompleted  = "completed"
	statusIncomplete = "incomplete"
	statusFailed     = "failed"
)

// declined is the text of a refusal without an explanation.
const declined = "The model declined to answer."

// item is one entry of an answer's output.
type item struct {
	id     string
	status string
	block  ir.Block
	cited  []annotation
}

// annotation marks the text that a web page backs up.
type annotation struct {
	start, end int
	source     ir.Citation
}

// annotate places the sources of a text that follows `before` characters.
func annotate(before int, block ir.Block) []annotation {
	annotations := make([]annotation, 0, len(block.Citations))
	for _, source := range block.Citations {
		annotations = append(annotations, annotation{start: before, end: before + utf8.RuneCountInString(block.Text), source: source})
	}

	return annotations
}

// itemID numbers the items of an answer, so that the IDs are the same each
// time the same answer is converted.
func itemID(base string, block ir.Block, index int) string {
	prefix := "msg_"

	switch block.Kind {
	case ir.KindReasoning:
		prefix = "rs_"
	case ir.KindSearch:
		prefix = "ws_"
	case ir.KindCall:
		prefixes := map[ir.ToolKind]string{ir.ToolFunction: "fc_", ir.ToolCustom: "ctc_", ir.ToolLocalShell: "lsh_", ir.ToolSearch: "tsc_"}
		prefix = prefixes[block.Call.Kind]
	case ir.KindText, ir.KindRefusal, ir.KindImage, ir.KindDocument, ir.KindResult:
	}

	return ir.AnswerID(prefix, base) + "_" + strconv.Itoa(index)
}

// write writes the item. While it is in progress it has no content yet.
func (item item) write(writer *wire.Writer) {
	writer.Object()

	switch item.block.Kind {
	case ir.KindReasoning:
		item.writeReasoning(writer)
	case ir.KindSearch:
		writer.Text("type", typeWebSearchCall)
		writer.Text("id", item.id)
		writer.Text("status", item.status)
		writer.Key("action")
		writer.Object()
		writer.Text("type", "search")
		writer.Text("query", item.block.Reasoning.Query)
		writer.EndObject()
	case ir.KindCall:
		item.writeCall(writer, *item.block.Call)
	case ir.KindText, ir.KindRefusal, ir.KindImage, ir.KindDocument, ir.KindResult:
		writer.Text("type", typeMessage)
		writer.Text("id", item.id)
		writer.Text("status", item.status)
		writer.Text("role", string(ir.RoleAssistant))
		writer.Key("content")
		writer.Array()

		if item.status != statusInProgress {
			item.writePart(writer)
		}

		writer.EndArray()
	}

	writer.EndObject()
}

// writePart writes the one content part that a message has.
func (item item) writePart(writer *wire.Writer) {
	writer.Object()

	if item.block.Kind == ir.KindRefusal {
		writer.Text("type", typeRefusal)
		writer.Text("refusal", item.block.Text)
		writer.EndObject()

		return
	}

	writer.Text("type", typeOutputText)
	writer.Text("text", item.block.Text)
	writer.Key("annotations")
	writer.Array()

	for _, mark := range item.cited {
		writer.Object()
		writer.Text("type", "url_citation")
		writer.Number("start_index", int64(mark.start))
		writer.Number("end_index", int64(mark.end))
		writer.Text("url", mark.source.URL)
		writer.Text("title", mark.source.Title)
		writer.EndObject()
	}

	writer.EndArray()
	writer.RawField("logprobs", "[]")
	writer.EndObject()
}

// writeReasoning hides Claude's blocks in an item that clients keep and send
// back without looking at it. Reasoning from Chat Completions is all in the
// summary, which they send back as well.
func (item item) writeReasoning(writer *wire.Writer) {
	writer.Text("type", typeReasoning)
	writer.Text("id", item.id)
	writer.Key("summary")
	writer.Array()

	reasoning := item.block.Reasoning
	if reasoning != nil {
		for _, text := range reasoning.Summary {
			writeSummary(writer, text)
		}
	}

	writer.EndArray()

	switch {
	case reasoning == nil:
	case reasoning.Claude != "":
		writer.Text(fieldEncryptedContent, ir.Pack(ir.ClaudePrefix, reasoning.Claude))
	case reasoning.Chat != "":
		writer.Text(fieldEncryptedContent, ir.PackField(reasoning.Chat))
	}
}

func writeSummary(writer *wire.Writer, text string) {
	writer.Object()
	writer.Text("type", typeSummaryText)
	writer.Text("text", text)
	writer.EndObject()
}

func (item item) writeCall(writer *wire.Writer, call ir.Call) {
	input := call.Input
	if item.status == statusInProgress {
		input = ""
	}

	switch call.Kind {
	case ir.ToolLocalShell:
		writer.Text("type", typeLocalShellCall)
		writer.Text("id", item.id)
		writer.Text("call_id", call.ID)
		writer.Text("status", item.status)
		writeAction(writer, call.Input)

		return
	case ir.ToolSearch:
		// The client runs the search, as it would for an OpenAI model.
		writer.Text("type", typeToolSearchCall)
		writer.Text("id", item.id)
		writer.Text("call_id", call.ID)
		writer.Text("execution", "client")
		writer.Text("status", item.status)
		writer.RawField("arguments", ir.FunctionInput(call))

		return
	case ir.ToolCustom:
		writer.Text("type", typeCustomCall)
	case ir.ToolFunction, ir.ToolWebSearch:
		writer.Text("type", typeFunctionCall)
	}

	writer.Text("id", item.id)
	writer.Text("call_id", call.ID)
	writer.Text("name", call.Name.Name)

	if call.Name.Namespace != "" {
		writer.Text("namespace", call.Name.Namespace)
	}

	if call.Kind == ir.ToolCustom {
		writer.Text("input", input)
	} else {
		writer.Text("arguments", input)
	}

	if call.Plaintext {
		// Codex takes exactly this value as a message that isn't encrypted.
		writer.RawField("encrypted_function_args", "[]")
	}

	writer.Text("status", item.status)
}

// writeAction writes the input of the local shell. Codex can only read an
// action with a list of strings as its command.
func writeAction(writer *wire.Writer, input string) {
	parsed := gjson.Parse(input)

	writer.Key("action")
	writer.Object()
	writer.Text("type", "exec")

	command := parsed.Get("command")

	switch {
	case command.IsArray():
		writer.RawField("command", command.Raw)
	case command.Type == gjson.String:
		writer.RawField("command", `["bash","-lc",`+wire.Quote(command.String())+"]")
	default:
		writer.RawField("command", "[]")
	}

	for _, name := range []string{"timeout_ms", "working_directory", "env"} {
		if value := parsed.Get(name); ir.Present(value) {
			writer.RawField(name, value.Raw)
		}
	}

	writer.EndObject()
}
