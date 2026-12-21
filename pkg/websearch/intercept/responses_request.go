package intercept

import (
	"bytes"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/protocol/scan"
	"github.com/spechtlabs/ai-gateway/pkg/translate/wire"
)

// functionName is the tool a model gets in the Responses format. It isn't
// `web_search`: GPT knows tools of OpenAI by their names, and refuses an
// ordinary one with the name of a tool it knows.
const functionName = "search_web"

// How many pages a client gets for each `search_context_size`. `medium` is
// the default of the format, and of the Interceptor.
const (
	fewResults  = 5
	manyResults = 20
)

// sources is what a client lists in `include` to get the addresses that a
// search found.
const sources = "web_search_call.action.sources"

// prepareResponses does the work of Prepare for the Responses format.
func prepareResponses(body []byte, native bool) ([]byte, Settings, humane.Error) {
	if !bytes.Contains(body, []byte(toolName)) {
		return body, Settings{}, nil
	}

	object, parseErr := scan.Parse(body)
	if parseErr != nil {
		return nil, Settings{}, parseErr
	}

	var (
		settings Settings
		changes  []scan.Change
	)

	if !native {
		var problem humane.Error

		if changes, settings, problem = replaceHosted(object); problem != nil {
			return nil, Settings{}, problem
		}
	}

	if converted, isChanged := convertItems(object.Get("input"), native); isChanged {
		changes = append(changes, scan.Change{Name: "input", Raw: converted})
	}

	if len(changes) == 0 {
		return body, settings, nil
	}

	return object.Edit(changes...), settings, nil
}

// isHosted reports whether a tool, or a choice of one, is OpenAI's web
// search. Its type has had several names, all with the same start.
func isHosted(tool gjson.Result) bool {
	return strings.HasPrefix(tool.Get("type").String(), toolName)
}

// replaceHosted puts an ordinary function in place of OpenAI's tool, and
// adjusts the fields that refer to it.
func replaceHosted(object scan.Object) ([]scan.Change, Settings, humane.Error) {
	var (
		settings Settings
		tools    []string
		found    bool
	)

	for _, tool := range object.Get("tools").Array() {
		if !isHosted(tool) {
			tools = append(tools, tool.Raw)

			continue
		}

		if found {
			continue // Two functions of one name are refused.
		}

		found = true
		settings = hostedSettings(tool)

		if problem := settings.checkDomains(); problem != nil {
			return nil, Settings{}, problem
		}

		tools = append(tools, function(settings))
	}

	if !found {
		return nil, Settings{}, nil
	}

	changes := []scan.Change{{Name: "tools", Raw: "[" + strings.Join(tools, ",") + "]"}}

	if choice := hostedChoice(object.Get("tool_choice")); choice != "" {
		changes = append(changes, scan.Change{Name: "tool_choice", Raw: choice})
	}

	// It counts the tools that run at the provider, and none is left.
	if limit := object.Get("max_tool_calls"); limit.Exists() {
		changes = append(changes, scan.Change{Name: "max_tool_calls"})
		settings.MaxUses = int(limit.Int())
	}

	if include := object.Get("include"); strings.Contains(include.Raw, toolName) {
		var kept string

		kept, settings.Sources = withoutSources(include)
		changes = append(changes, scan.Change{Name: "include", Raw: kept})
	}

	return changes, settings, nil
}

// withoutSources removes what only OpenAI's tool can add to an answer, and
// reports whether the client asked for the sources of a search.
func withoutSources(include gjson.Result) (string, bool) {
	var kept []string

	wanted := false

	for _, entry := range include.Array() {
		wanted = wanted || entry.String() == sources

		if !strings.HasPrefix(entry.String(), toolName) {
			kept = append(kept, entry.Raw)
		}
	}

	return "[" + strings.Join(kept, ",") + "]", wanted
}

// hostedSettings reads the definition of OpenAI's tool. AgentCore searches
// an index, which is what `external_web_access: false` asks for, so there is
// nothing to set for that.
// https://developers.openai.com/api/docs/guides/tools-web-search
func hostedSettings(tool gjson.Result) Settings {
	settings := Settings{
		AllowedDomains: texts(tool.Get("filters.allowed_domains")), BlockedDomains: texts(tool.Get("filters.blocked_domains")),
		UserLocation: locationOf(tool.Get("user_location")),
	}

	switch tool.Get("search_context_size").String() {
	case "low":
		settings.MaxResults = fewResults
	case "high":
		settings.MaxResults = manyResults
	}

	return settings
}

// function returns the definition the model gets.
func function(settings Settings) string {
	writer := wire.NewWriter(len(description) + len(schema) + 256)
	writer.Object()
	writer.Text("type", "function")
	writer.Text("name", functionName)
	writer.Text("description", describeTool(settings))
	writer.RawField("parameters", schema)
	writer.Flag("strict", false)
	writer.EndObject()

	return string(writer.Bytes())
}

// hostedChoice returns the choice of the function where the client chose
// OpenAI's tool, alone or in a list, or nothing to keep it.
func hostedChoice(choice gjson.Result) string {
	const chosen = `{"type":"function","name":"` + functionName + `"}`

	if isHosted(choice) {
		return chosen
	}

	allowed := choice.Get("tools")
	if choice.Get("type").String() != "allowed_tools" || !strings.Contains(allowed.Raw, toolName) {
		return ""
	}

	list := make([]string, 0, len(allowed.Array()))

	for _, tool := range allowed.Array() {
		if isHosted(tool) {
			list = append(list, chosen)
		} else {
			list = append(list, tool.Raw)
		}
	}

	return edit(choice, scan.Change{Name: "tools", Raw: "[" + strings.Join(list, ",") + "]"})
}

// convertItems returns the input as the model saw it, and whether that
// differs from what the client sent: the item of a search becomes the
// model's call, and the item with the searches of a round their results.
//
// The loop uses this function for what it sends, and Prepare for what the
// client sends back, so both give the same conversation. With onlyOwn, the
// searches of the provider stay as they are.
func convertItems(input gjson.Result, onlyOwn bool) (string, bool) {
	if !input.IsArray() || !strings.Contains(input.Raw, toolName) {
		return "", false
	}

	items := input.Array()
	calls, isMissing := matchCalls(items)
	converted := make([]string, 0, len(items)+1)
	changed := false

	for index, item := range items {
		switch round, isRound := roundIn(item); {
		case isRound:
			changed = true

			converted = append(converted, resultsOf(round, isMissing)...)
		case item.Get("type").String() != typeSearchItem:
			converted = append(converted, item.Raw)
		case calls[index] != nil:
			converted, changed = append(converted, calls[index].call()), true
		case isForeign(items, index) || (onlyOwn && !strings.HasPrefix(item.Get("id").String(), ownItem)):
			converted = append(converted, item.Raw)
		default:
			// The results are gone, for example because they were at another
			// provider. The model learns what was searched for.
			changed = true

			if lost, isKnown := lostSearch(item, index); isKnown {
				converted = append(converted, lost.call(), lost.result())
			}
		}
	}

	if !changed {
		return "", false
	}

	return "[" + strings.Join(converted, ",") + "]", true
}

// resultsOf returns the results of a round. Searches whose item is gone get
// their call back first.
func resultsOf(round []recorded, isMissing map[string]bool) []string {
	list := make([]string, 0, len(round))

	for _, single := range round {
		if isMissing[single.id] {
			list = append(list, single.call())
		}
	}

	for _, single := range round {
		list = append(list, single.result())
	}

	return list
}

// matchCalls finds the searches that the items of a search stand for, by the
// index of the item. A round follows the items of its searches. The second
// result has the IDs of searches whose item is gone.
func matchCalls(items []gjson.Result) (map[int]*recorded, map[string]bool) {
	calls, missing := map[int]*recorded{}, map[string]bool{}

	var open []int

	for index, item := range items {
		if item.Get("type").String() == typeSearchItem {
			open = append(open, index)

			continue
		}

		round, isRound := roundIn(item)
		if !isRound {
			continue
		}

		for position := len(round) - 1; position >= 0; position-- {
			if len(open) == 0 {
				missing[round[position].id] = true

				continue
			}

			calls[open[len(open)-1]] = &round[position]
			open = open[:len(open)-1]
		}
	}

	return calls, missing
}

// isForeign reports whether the results of a search are in an item before
// it that pkg/translate wrote for a search of Claude's provider.
func isForeign(items []gjson.Result, index int) bool {
	return index > 0 && strings.HasPrefix(items[index-1].Get("encrypted_content").String(), claudeContent)
}
