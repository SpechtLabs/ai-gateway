package intercept

import (
	"strconv"
	"strings"
	"unicode"

	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/protocol/scan"
	"github.com/spechtlabs/ai-gateway/pkg/translate/ir"
	"github.com/spechtlabs/ai-gateway/pkg/translate/wire"
	"github.com/spechtlabs/ai-gateway/pkg/websearch"
)

const (
	typeSearchItem   = "web_search_call"
	typeReasoning    = "reasoning"
	typeFunctionCall = "function_call"
	typeMessage      = "message"

	statusInProgress = "in_progress"
	statusCompleted  = "completed"
	statusFailed     = "failed"

	// ownItem starts the IDs of the items this package writes.
	ownItem = "ws_aigw_"

	// ownRound starts the ID of the item with the results of a round.
	ownRound = "rs_aigw_"

	// maxID is how much of a call's ID goes into the ID of an item. OpenAI
	// allows 64 characters.
	maxID = 48

	// claudeContent starts what pkg/translate hides in a reasoning item.
	claudeContent = ir.ClaudePrefix

	// resultsLost is part of the conversation the model saw, see explain.
	resultsLost = "The results of this search are no longer available. Search again if you need them."
)

// recorded is a search the way the model saw it.
type recorded struct {
	// id is the model's ID of the call, and arguments its input.
	id, arguments string

	// output is the text the model got.
	output string
}

func (recorded recorded) call() string {
	writer := wire.NewWriter(len(recorded.arguments) + 128)
	writer.Object()
	writer.Text("type", typeFunctionCall)
	writer.Text("call_id", recorded.id)
	writer.Text("name", functionName)
	writer.Text("arguments", recorded.arguments)
	writer.EndObject()

	return string(writer.Bytes())
}

func (recorded recorded) result() string {
	writer := wire.NewWriter(len(recorded.output) + 128)
	writer.Object()
	writer.Text("type", "function_call_output")
	writer.Text("call_id", recorded.id)
	writer.Text("output", recorded.output)
	writer.EndObject()

	return string(writer.Bytes())
}

// text returns what the model reads about a search.
func (found finding) text() string {
	switch {
	case found.code != "":
		return explain(found.code)
	case len(found.pages) == 0:
		return nothingFound
	}

	var text strings.Builder

	for index, page := range found.pages {
		if index > 0 {
			text.WriteString("\n\n")
		}

		page = clean(page)
		text.WriteString(describe(page) + "\n\n" + page.Text)
	}

	return text.String()
}

// roundItem returns the item that carries the results of a round. Clients
// keep a reasoning item and send it back without looking at it, and pkg/envelope
// seals what is inside.
func roundItem(searches []search, findings []finding) string {
	content := wire.NewWriter(1 << 12)
	content.Object()
	content.Key("searches")
	content.Array()

	for index, asked := range searches {
		content.Object()
		content.Text("call_id", asked.id)
		content.Text("arguments", argumentsOf(asked.input))
		content.Text("output", findings[index].text())
		content.EndObject()
	}

	content.EndArray()
	content.EndObject()

	writer := wire.NewWriter(len(content.Bytes())*4/3 + 256)
	writer.Object()
	writer.Text("type", typeReasoning)
	writer.Text("id", ownRound+shortID(searches[0].id))
	writer.RawField("summary", "[]")
	writer.Text("encrypted_content", ir.Pack(websearch.RoundPrefix, string(content.Bytes())))
	writer.EndObject()

	return string(writer.Bytes())
}

// roundIn returns the searches in an item that roundItem wrote.
func roundIn(item gjson.Result) ([]recorded, bool) {
	if item.Get("type").String() != typeReasoning {
		return nil, false
	}

	content, isOwn := ir.Unpack(websearch.RoundPrefix, item.Get("encrypted_content").String())
	if !isOwn {
		return nil, false
	}

	var round []recorded

	for _, entry := range gjson.Get(content, "searches").Array() {
		round = append(round, recorded{id: entry.Get("call_id").String(), arguments: entry.Get("arguments").String(), output: entry.Get("output").String()})
	}

	return round, len(round) > 0
}

// argumentsOf returns the input of a call. One that was cut off isn't JSON,
// and providers refuse it in a conversation.
func argumentsOf(input string) string {
	if !scan.Valid([]byte(input)) {
		return "{}"
	}

	return input
}

// lostSearch makes a search of an item whose results are gone. An item that
// doesn't even say what was searched for has nothing to tell.
func lostSearch(item gjson.Result, index int) (recorded, bool) {
	action := item.Get("action")

	query := action.Get("query").String()
	for _, name := range []string{"queries.0", "pattern", "url"} {
		if query == "" {
			query = action.Get(name).String()
		}
	}

	if query == "" {
		return recorded{}, false
	}

	return recorded{id: "call_search_" + strconv.Itoa(index), arguments: `{"query":` + wire.Quote(query) + `}`, output: resultsLost}, true
}

// searchItem returns the item that the client shows for a search. Without a
// status it is only announced, and then OpenAI doesn't say more either.
func searchItem(asked search, status string, addresses []string) string {
	writer := wire.NewWriter(256)
	writer.Object()
	writer.Text("type", typeSearchItem)
	writer.Text("id", ownItem+shortID(asked.id))
	writer.Text("status", status)

	if status != statusInProgress {
		query := queryOf(asked.input)

		writer.Key("action")
		writer.Object()
		writer.Text("type", "search")
		writer.Text("query", query)
		writer.RawField("queries", "["+wire.Quote(query)+"]")

		if addresses != nil {
			writer.Key("sources")
			writer.Array()

			for _, address := range addresses {
				writer.Object()
				writer.Text("type", "url")
				writer.Text("url", address)
				writer.EndObject()
			}

			writer.EndArray()
		}

		writer.EndObject()
	}

	writer.EndObject()

	return string(writer.Bytes())
}

// shortID makes a part of an item's ID of the ID of a call.
func shortID(id string) string {
	kept := strings.Map(func(char rune) rune {
		if char > unicode.MaxASCII || (!unicode.IsLetter(char) && !unicode.IsDigit(char) && char != '_' && char != '-') {
			return -1
		}

		return char
	}, id)

	return kept[max(0, len(kept)-maxID):]
}

// isSearchFunction reports whether an item is the model's call of our tool.
func isSearchFunction(item gjson.Result) bool {
	return item.Get("type").String() == typeFunctionCall && item.Get("name").String() == functionName && item.Get("namespace").String() == ""
}

// forClient reports whether the client has to do something with an item
// before the model can go on.
func forClient(item gjson.Result) bool {
	switch item.Get("type").String() {
	case typeMessage, typeReasoning, typeSearchItem:
		return false
	default:
		return true
	}
}

// sendable returns an item of an answer the way it goes back to the model,
// or nothing if it can't. The provider doesn't store the answer, so it would
// look for an ID in vain, and reasoning without its content is only an ID.
func sendable(item gjson.Result) string {
	if item.Get("type").String() == typeReasoning && item.Get("encrypted_content").String() == "" &&
		len(item.Get("summary").Array()) == 0 && len(item.Get("content").Array()) == 0 {
		return ""
	}

	return edit(item, scan.Change{Name: "id"})
}
