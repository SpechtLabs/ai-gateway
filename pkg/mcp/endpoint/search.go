package endpoint

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/mcp/rpc"
)

// Tool search is a mode of the combined address, `/mcp?tools=search`, for
// a client that puts every definition of a tool into the model's context.
// Its list has two tools in place of all of them: one that finds tools by
// words, and one that calls a tool it found.
//
// The mode is in the address of every request, so nothing of it is kept
// in a session and every replica answers alike.

const (
	// modeParameter is the query parameter that picks how the combined
	// address shows its tools, and modeSearch its one value.
	modeParameter = "tools"
	modeSearch    = "search"

	// searchName and callName are the two tools of the mode.
	searchName = "search_tools"
	callName   = "call_tool"

	// defaultMatches and maxMatches bound how many tools one search
	// returns.
	defaultMatches = 8
	maxMatches     = 25

	fieldName      = "name"
	fieldArguments = "arguments"

	searchInstructions = "The tools of every MCP server you can use through this gateway, behind two tools. " +
		"Call `search_tools` first, with a few words that say what you want to do. It returns the tools that match, each with its name and input schema. " +
		"Then call `call_tool` with a name it returned and arguments that fit that tool's input schema."

	searchHint = "Call `search_tools` to find the tools you can use, and pass `call_tool` a name it returned."

	noMatch = "No tool matches those words. Try other words: say what you want to do in two to five words, or name the service you want to use."

	// searchDefinitions is the list of tools in the mode. It is the same
	// bytes for everybody and on every turn.
	searchDefinitions = `[{"name":"search_tools","title":"Search tools",` +
		`"description":"Finds tools of the MCP servers behind this gateway by keywords. Returns the best matches, each with its name, description and input schema. Call it before call_tool, and again with other words if nothing fits.",` +
		`"inputSchema":{"type":"object","properties":{` +
		`"query":{"type":"string","maxLength":256,"description":"A few words that say what you want to do, such as \"create issue\" or \"search documents\"."},` +
		`"limit":{"type":"integer","minimum":1,"maximum":25,"default":8,"description":"How many tools to return at most."}},"required":["query"]},` +
		`"outputSchema":{"type":"object","properties":{"tools":{"type":"array","description":"The matches, the best first.","items":{"type":"object","properties":{` +
		`"name":{"type":"string","description":"The name to pass to call_tool."},"title":{"type":"string"},"description":{"type":"string"},` +
		`"inputSchema":{"type":"object","description":"The JSON Schema of the tool's arguments."}},"required":["name","inputSchema"]}}},"required":["tools"]},` +
		`"annotations":{"readOnlyHint":true}},` +
		`{"name":"call_tool","title":"Call a tool",` +
		`"description":"Calls a tool that search_tools returned. The answer is the answer of that tool.",` +
		`"inputSchema":{"type":"object","properties":{` +
		`"name":{"type":"string","description":"The name of the tool, exactly as search_tools returned it."},` +
		`"arguments":{"type":"object","description":"The arguments of the tool, as its input schema describes them."}},"required":["name"]}}]`
)

// searching reports whether a request is in the tool search mode.
func searching(request *http.Request) bool {
	return request.URL.RawQuery != "" && request.URL.Query().Get(modeParameter) == modeSearch
}

// modeOf reads the mode of a request at the combined address. It has
// answered already when it reports false as its second value.
func modeOf(writer http.ResponseWriter, request *http.Request) (bool, bool) {
	if request.URL.RawQuery == "" || !request.URL.Query().Has(modeParameter) || searching(request) {
		return searching(request), true
	}

	// A misspelled value would otherwise give the client every tool,
	// which is what it wanted to avoid.
	refuse(writer, http.StatusBadRequest, nil, rpc.CodeInvalidRequest, humane.New("The address names a mode of the tool list that this gateway doesn't have.",
		"Use `/mcp?tools=search` for the two search tools, or `/mcp` for every tool."))

	return false, false
}

// instructionsOf is what the combined address tells a model about itself.
func instructionsOf(request *http.Request) string {
	if searching(request) {
		return searchInstructions
	}

	return combinedInstructions
}

// unwrap turns a call of `call_tool` into the call it stands for, so that
// everything after it sees the call a client at the plain combined
// address would have sent. It reports true for a call of `search_tools`,
// which the gateway answers itself. Any other message stays as it was.
func unwrap(message rpc.Message, body []byte) (rpc.Message, []byte, bool) {
	if message.Method != rpc.MethodToolsCall {
		return message, body, false
	}

	var params map[string]json.RawMessage

	// Params that are no object name no tool.
	_ = json.Unmarshal(message.Params, &params)

	switch rpc.Text(params[fieldName]) {
	case searchName:
		return message, body, true
	case callName:
	default:
		return message, body, false
	}

	var inner struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}

	// Arguments that are no object name no tool, which no server has.
	_ = json.Unmarshal(params[fieldArguments], &inner)

	// Everything else in the params stays: the revision, a token for
	// progress, the answers to a server's questions.
	params[fieldName], _ = json.Marshal(inner.Name)

	delete(params, fieldArguments)

	if arguments := object(inner.Arguments); arguments != nil {
		params[fieldArguments] = arguments
	}

	// What was just decoded always encodes.
	message.Params, _ = json.Marshal(params)
	body, _ = json.Marshal(message)

	return message, body, false
}

// object returns arguments as the object they are. Some models write an
// object inside an object as a string of JSON, and that is read as what
// it holds.
func object(arguments json.RawMessage) json.RawMessage {
	if text := rpc.Text(arguments); strings.HasPrefix(strings.TrimSpace(text), "{") && json.Valid([]byte(text)) {
		return json.RawMessage(text)
	}

	return arguments
}

// listSearch answers `tools/list` in the mode.
func (handler *Handler) listSearch(writer http.ResponseWriter, passing exchange) int {
	result := map[string]any{fieldTools: json.RawMessage(searchDefinitions)}
	if passing.era.modern {
		result[fieldResultType], result["ttlMs"], result["cacheScope"] = resultComplete, toolsLifetime, scopePrivate
	}

	// A constant and strings always encode.
	encoded, _ := json.Marshal(result)
	write(writer, http.StatusOK, rpc.Result(passing.message.ID, encoded))

	return http.StatusOK
}

// match is one tool in the answer of `search_tools`.
type match struct {
	Name        string          `json:"name"`
	Title       string          `json:"title,omitempty"`
	Description string          `json:"description,omitempty"`
	Schema      json.RawMessage `json:"inputSchema"`
}

// searchTools answers a call of `search_tools`: the best matches among
// the tools the person has in the list of the plain combined address. It
// is a tool result with HTTP 200 whatever it found.
func (handler *Handler) searchTools(writer http.ResponseWriter, request *http.Request, passing exchange) {
	query, limit := wanted(passing.message)
	if query == "" {
		encoded, _ := json.Marshal(toolResult(passing, "The search needs words to look for. Pass `query` a few words that say what you want to do.", true))
		write(writer, http.StatusOK, rpc.Result(passing.message.ID, encoded))

		return
	}

	keys, lists, _ := handler.gather(request, passing)

	var candidates []candidate

	for index, key := range keys {
		for _, definition := range lists[index] {
			if entry, named := candidateOf(key, definition); named {
				candidates = append(candidates, entry)
			}
		}
	}

	matches := []match{}

	for _, found := range rank(candidates, query, limit) {
		schema := found.schema
		if len(schema) == 0 {
			schema = json.RawMessage(`{"type":"object"}`)
		}

		matches = append(matches, match{Name: found.name, Title: found.title, Description: found.description, Schema: schema})
	}

	// Strings and what a server's answer was decoded from always encode.
	structured, _ := json.Marshal(map[string]any{fieldTools: matches})

	text := string(structured)
	if len(matches) == 0 {
		text = noMatch
	}

	result := toolResult(passing, text, false)
	result["structuredContent"] = json.RawMessage(structured)

	encoded, _ := json.Marshal(result)
	write(writer, http.StatusOK, rpc.Result(passing.message.ID, encoded))
}

// wanted reads the arguments of a call of `search_tools`: the query, and
// how many tools to return. A limit that is missing, no number or out of
// its bounds is put right instead of refused.
func wanted(message rpc.Message) (string, int) {
	var params struct {
		Arguments struct {
			Query string          `json:"query"`
			Limit json.RawMessage `json:"limit"`
		} `json:"arguments"`
	}

	// Arguments of another shape have no query.
	_ = json.Unmarshal(message.Params, &params)

	limit, limitErr := strconv.Atoi(strings.Trim(string(params.Arguments.Limit), `"`))
	if limitErr != nil || limit < 1 {
		limit = defaultMatches
	}

	return strings.TrimSpace(params.Arguments.Query), min(limit, maxMatches)
}
