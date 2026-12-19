package intercept

import (
	"encoding/hex"
	"maps"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/translate/wire"
	"github.com/spechtlabs/ai-gateway/pkg/websearch"
)

const (
	roleUser      = "user"
	roleAssistant = "assistant"

	typeText          = "text"
	typeToolUse       = "tool_use"
	typeToolResult    = "tool_result"
	typeServerToolUse = "server_tool_use"
	typeSearchResult  = "web_search_tool_result"
	typeSearchError   = "web_search_tool_result_error"
	typeCitation      = "web_search_result_location"
)

const (
	// clientID and serverID start the IDs of ordinary and of server tools.
	// Clients check the second one.
	clientID = "toolu_"
	serverID = "srvtoolu_"

	// encodedID starts the rest of a server ID that holds another kind of
	// ID in hexadecimal.
	encodedID = serverID + "0aigw"

	// ownContent starts the `encrypted_content` this package wrote. What
	// follows is exactly the text the model got for the result.
	ownContent = "aigw.search.v1:"

	// maxText bounds the text of one result in characters. The services
	// promise excerpts, but no length.
	maxText = 12000

	// maxDepth bounds the recursion of normalize.
	maxDepth = 200
)

// The codes of Anthropic's error blocks.
// https://platform.claude.com/docs/en/agents-and-tools/tool-use/web-search-tool#errors
const (
	codeInvalidInput = "invalid_tool_input"
	codeMaxUses      = "max_uses_exceeded"
	codeUnavailable  = "unavailable"
)

// nothingFound and explain are part of the conversation the model saw.
// Changing one breaks prompt caches and signed reasoning of running sessions.
const nothingFound = "The search found no pages."

func explain(code string) string {
	switch code {
	case codeInvalidInput:
		return "The search did not run, because the input has no `query` with text."
	case codeMaxUses:
		return "The search did not run, because the limit of searches is reached. Answer with what you have."
	case "query_too_long":
		return "The search did not run, because the query is too long."
	case "too_many_requests":
		return "The search did not run, because there are too many at the moment."
	default:
		return "The search did not work. The web search is not available at the moment."
	}
}

func isSearchUse(block gjson.Result) bool {
	return block.Get("type").String() == typeServerToolUse && block.Get("name").String() == toolName
}

func isSearchResult(block gjson.Result) bool {
	return block.Get("type").String() == typeSearchResult
}

// toServerID turns the ID of the model's call into one of a server tool. It
// can be reversed, so the model's ID needs no place of its own.
func toServerID(id string) string {
	if rest, isUsual := strings.CutPrefix(id, clientID); isUsual && plainID(rest) && !strings.HasPrefix(serverID+rest, encodedID) {
		return serverID + rest
	}

	return encodedID + hex.EncodeToString([]byte(id))
}

func toClientID(id string) string {
	if encoded, isEncoded := strings.CutPrefix(id, encodedID); isEncoded {
		if decoded, decodeErr := hex.DecodeString(encoded); decodeErr == nil {
			return string(decoded)
		}
	}

	return clientID + strings.TrimPrefix(id, serverID)
}

// plainID reports whether an ID only has characters Anthropic allows in the
// ID of a server tool.
func plainID(id string) bool {
	return id != "" && !strings.ContainsFunc(id, func(char rune) bool {
		return char != '_' && (char > unicode.MaxASCII || (!unicode.IsLetter(char) && !unicode.IsDigit(char)))
	})
}

// toolUse returns the model's call of a server_tool_use block.
func toolUse(block gjson.Result) string {
	writer := wire.NewWriter(len(block.Raw) + 64)
	writer.Object()
	writer.Text("type", typeToolUse)
	writer.Text("id", toClientID(block.Get("id").String()))
	writer.Text("name", toolName)
	writer.Key("input")

	if input := block.Get("input"); input.IsObject() {
		normalize(writer, input, 0)
	} else {
		writer.Raw("{}")
	}

	cacheControl(writer, block)
	writer.EndObject()

	return string(writer.Bytes())
}

// toolResult returns what the model got for a call. A search without a
// result was cut off, or put off by Anthropic, and didn't run.
func toolResult(id string, block gjson.Result) string {
	content := block.Get("content")

	writer := wire.NewWriter(len(block.Raw) + 256)
	writer.Object()
	writer.Text("type", typeToolResult)
	writer.Text("tool_use_id", toClientID(id))
	writer.Key("content")
	writer.Array()

	pages := content.IsArray()

	switch {
	case !pages:
		textBlock(writer, explain(content.Get("error_code").String()))
	case len(content.Array()) == 0:
		textBlock(writer, nothingFound)
	default:
		for _, page := range content.Array() {
			textBlock(writer, textOf(page))
		}
	}

	writer.EndArray()

	if !pages {
		writer.Flag("is_error", true)
	}

	cacheControl(writer, block)
	writer.EndObject()

	return string(writer.Bytes())
}

func textBlock(writer *wire.Writer, text string) {
	writer.Object()
	writer.Text("type", typeText)
	writer.Text("text", text)
	writer.EndObject()
}

// cacheControl keeps the client's cache breakpoint.
func cacheControl(writer *wire.Writer, block gjson.Result) {
	if control := block.Get("cache_control"); control.IsObject() {
		writer.Key("cache_control")
		normalize(writer, control, 0)
	}
}

// textOf returns the text of a result. Only Anthropic can read the results
// of its own searches, so of those the title and the address remain.
func textOf(page gjson.Result) string {
	if own, isOwn := strings.CutPrefix(page.Get("encrypted_content").String(), ownContent); isOwn {
		return own
	}

	return describe(websearch.Result{Title: page.Get("title").String(), URL: page.Get("url").String(), Published: page.Get("page_age").String()}) +
		"\n\nThe text of this page is no longer available."
}

func describe(page websearch.Result) string {
	text := "Title: " + page.Title + "\nAddress: " + page.URL
	if page.Published != "" {
		text += "\nDate: " + page.Published
	}

	return text
}

// useBlock returns the client's block for a call of the model.
func useBlock(id, input string) string {
	writer := wire.NewWriter(len(input) + 128)
	writer.Object()
	writer.Text("type", typeServerToolUse)
	writer.Text("id", toServerID(id))
	writer.Text("name", toolName)
	writer.RawField("input", input)
	writer.EndObject()

	return string(writer.Bytes())
}

// resultBlock returns the client's block with the pages of a search.
func resultBlock(id string, pages []websearch.Result) string {
	writer := startResult(id)
	writer.Array()

	for _, page := range pages {
		page = clean(page)

		writer.Object()
		writer.Text("type", "web_search_result")
		writer.Text("title", page.Title)
		writer.Text("url", page.URL)
		writer.Text("encrypted_content", ownContent+describe(page)+"\n\n"+page.Text)

		if page.Published == "" {
			writer.RawField("page_age", "null")
		} else {
			writer.Text("page_age", page.Published)
		}

		writer.EndObject()
	}

	writer.EndArray()
	writer.EndObject()

	return string(writer.Bytes())
}

// errorBlock returns the client's block for a search that didn't work.
func errorBlock(id, code string) string {
	writer := startResult(id)
	writer.Object()
	writer.Text("type", typeSearchError)
	writer.Text("error_code", code)
	writer.EndObject()
	writer.EndObject()

	return string(writer.Bytes())
}

func startResult(id string) *wire.Writer {
	writer := wire.NewWriter(1 << 10)
	writer.Object()
	writer.Text("type", typeSearchResult)
	writer.Text("tool_use_id", toServerID(id))
	writer.Key("content")

	return writer
}

// clean makes sure that the text survives the way to the client and back.
func clean(page websearch.Result) websearch.Result {
	valid := func(text string) string { return strings.ToValidUTF8(text, "�") }
	page = websearch.Result{URL: valid(page.URL), Title: valid(page.Title), Text: valid(page.Text), Published: valid(page.Published)}

	if page.Title == "" {
		page.Title = page.URL
	}

	page.Text = shorten(page.Text, maxText)

	return page
}

// shorten cuts a text to a number of characters, between two words if there
// is a space in the second half.
func shorten(text string, limit int) string {
	if utf8.RuneCountInString(text) <= limit {
		return text
	}

	runes := []rune(text)
	end := limit

	for end > limit/2 && !unicode.IsSpace(runes[end]) {
		end--
	}

	if end == limit/2 {
		end = limit
	}

	return strings.TrimRightFunc(string(runes[:end]), unicode.IsSpace)
}

// canonical writes a block in a fixed form: the type first, the other fields
// by name, no extra spaces and no fields that are null. Clients write blocks
// each in their own way, and the loop has to send the same bytes without
// knowing the client. It returns nothing for a block the provider would
// refuse in a conversation.
func canonical(block gjson.Result) string {
	fields := map[string]gjson.Result{}

	block.ForEach(func(key, value gjson.Result) bool {
		if value.Type != gjson.Null {
			fields[key.String()] = value
		}

		return true
	})

	if fields["type"].String() == typeText && strings.TrimSpace(fields["text"].String()) == "" {
		return ""
	}

	writer := wire.NewWriter(len(block.Raw))
	writer.Object()

	if kind, isTyped := fields["type"]; isTyped {
		writer.Text("type", kind.String())
		delete(fields, "type")
	}

	for _, name := range slices.Sorted(maps.Keys(fields)) {
		if name == "citations" {
			citations(writer, fields[name])

			continue
		}

		writer.Key(name)
		normalize(writer, fields[name], 0)
	}

	writer.EndObject()

	return string(writer.Bytes())
}

// citations leaves out the ones of a web search, which refer to a tool the
// model doesn't have.
func citations(writer *wire.Writer, list gjson.Result) {
	var kept []gjson.Result

	for _, citation := range list.Array() {
		if citation.Get("type").String() != typeCitation {
			kept = append(kept, citation)
		}
	}

	if len(kept) == 0 {
		return
	}

	writer.Key("citations")
	writer.Array()

	for _, citation := range kept {
		normalize(writer, citation, 0)
	}

	writer.EndArray()
}

// normalize writes a value without extra spaces and with the same escapes
// for the same text. The order of fields stays.
func normalize(writer *wire.Writer, value gjson.Result, depth int) {
	switch {
	case depth > maxDepth:
		writer.Raw(value.Raw)
	case value.IsObject():
		writer.Object()
		value.ForEach(func(key, member gjson.Result) bool {
			writer.Key(key.String())
			normalize(writer, member, depth+1)

			return true
		})
		writer.EndObject()
	case value.IsArray():
		writer.Array()
		value.ForEach(func(_, element gjson.Result) bool {
			normalize(writer, element, depth+1)

			return true
		})
		writer.EndArray()
	case value.Type == gjson.String:
		writer.String(value.String())
	default:
		writer.Raw(value.Raw)
	}
}
