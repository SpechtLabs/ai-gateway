package convert

import (
	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/protocol"
)

// The texts that take the place of something encrypted. They are part of the
// conversation, so changing one breaks the prompt cache of every converted
// session once.
const (
	// lostMessage replaces a message between agents. It has no characters
	// that need escaping, because it also goes into nested JSON.
	lostMessage = "[The gateway moved this conversation to another provider, which can't read this encrypted message. Its content is lost. Ask the sender to repeat it if you need it.]"

	// summaryIntro precedes the portable summary of a compaction.
	summaryIntro = "The earlier part of this conversation was compacted. This is a summary of it:\n\n"

	// searchFailed and codeFailed are Anthropic's results of a server tool
	// that didn't work.
	searchFailed = `{"type":"web_search_tool_result_error","error_code":"unavailable"}`
	codeFailed   = `{"type":"code_execution_tool_result_error","error_code":"unavailable"}`
)

// isEncryptedField reports whether a field always holds something only a
// provider can read.
//
// In the Responses format `encrypted_content` is on reasoning and compaction
// items, in parts of type `encrypted_content` in agent messages and tool
// results, and, when the client asks for output.encrypted_content, on
// messages and every kind of call: see ResponseItem,
// AgentMessageInputContent and FunctionCallOutputContentItem in
// codex-rs/protocol/src/models.rs of github.com/openai/codex.
//
// In the Messages format it is on the results of a web search. Citations
// point to them with `encrypted_index`, and code execution has
// `encrypted_stdout`.
//
// Claude's own thinking has other fields, `signature` and `data`. Those pass
// through, unless they carry a sealed value.
func isEncryptedField(kind, key string) bool {
	switch key {
	case "encrypted_content", "encrypted_index", "encrypted_stdout":
		return true
	case "data":
		// Chat Completions of gateways that pass reasoning through.
		return kind == "reasoning.encrypted"
	default:
		return false
	}
}

// isPlainText reports whether a field holds text for the model. A sealed
// value in there was pasted or printed, and no provider will decrypt it.
func isPlainText(key string) bool {
	switch key {
	case "text", "content", "output", "thinking", "input", "instructions", "system", "refusal":
		return true
	default:
		return false
	}
}

// opaque reports whether a member describes data of the user, whose field
// names mean nothing to us: a tool could have a parameter that is called
// encrypted_content.
func opaque(key string) bool {
	switch key {
	case "parameters", "input_schema", "output_schema", "schema", "metadata", "client_metadata":
		return true
	default:
		return false
	}
}

// isCompaction reports whether an item is a compacted conversation.
// `compaction_summary` is an alias in codex-rs/protocol/src/models.rs.
func isCompaction(kind string) bool {
	return kind == "compaction" || kind == "compaction_summary" || kind == "context_compaction"
}

// isNativeThinking reports whether a block is Claude's reasoning.
func isNativeThinking(kind string) bool {
	return kind == "thinking" || kind == "redacted_thinking"
}

// convert decides what happens to an object with fields the target can't
// read.
func (walker *walker) convert(kind string, members []part, removed []bool, lost []lostField) verdict {
	if isCompaction(kind) {
		return walker.compaction(members, removed, lost)
	}

	switch kind {
	case "reasoning":
		walker.report.Reasoning++

		if !filled(valueOf(members, "summary")) && !filled(valueOf(members, "content")) {
			return verdict{drop: true}
		}

		// With `store: false` the provider looks an ID up only to find that
		// it never kept the item. Codex leaves out IDs as well.
		for index, member := range members {
			removed[index] = removed[index] || member.key == "id"
		}

		return walker.without(members, removed, lost)
	case "thinking", "redacted_thinking", "reasoning.encrypted":
		walker.report.Reasoning++

		return verdict{drop: true}
	case "encrypted_content":
		walker.report.Messages++

		return verdict{replace: walker.textBlock(lostMessage)}
	case "web_search_result":
		// The block around it becomes an error, see member.
		walker.report.Searches++

		return verdict{drop: true}
	case "encrypted_code_execution_result":
		walker.report.Searches++

		return verdict{replace: []byte(codeFailed)}
	}

	if hasKey(members, "encrypted_index") {
		walker.report.Citations++

		return verdict{drop: true}
	}

	walker.report.Other++

	return walker.without(members, removed, lost)
}

// compaction replaces a compacted conversation by its summary. It is the
// only copy of what was said before, so it can't just be dropped.
func (walker *walker) compaction(members []part, removed []bool, lost []lostField) verdict {
	if isText(valueOf(members, "content")) {
		// Anthropic's compaction blocks are readable text already.
		walker.report.Other++

		return walker.without(members, removed, lost)
	}

	for _, field := range lost {
		if field.summary == "" {
			continue
		}

		walker.report.Compactions++

		block := walker.textBlock(summaryIntro + field.summary)
		if walker.request.Format == protocol.FormatMessages {
			return verdict{replace: block}
		}

		return verdict{replace: append(append([]byte(`{"type":"message","role":"user","content":[`), block...), `]}`...)}
	}

	walker.problem = newCompactionError()

	return verdict{}
}

// without keeps an object, but not its lost fields.
func (walker *walker) without(members []part, removed []bool, lost []lostField) verdict {
	for _, field := range lost {
		removed[field.index] = true
	}

	walker.edits = append(walker.edits, removals(members, removed)...)

	return verdict{}
}

// textBlock returns a text in the format of the request.
func (walker *walker) textBlock(text string) []byte {
	if walker.request.Format == protocol.FormatResponses {
		return textPart("input_text", text)
	}

	return textPart("text", text)
}

// valueOf returns a member's value. A missing one doesn't exist.
func valueOf(members []part, key string) gjson.Result {
	for _, member := range members {
		if member.key == key {
			return member.value
		}
	}

	return gjson.Result{}
}
