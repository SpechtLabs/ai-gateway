package mockprovider

import (
	"strings"

	"github.com/tidwall/gjson"
)

// webSearch is the name of the search tool, and the start of the types of
// those that the provider runs itself.
const webSearch = "web_search"

// gatewaySearch is the ordinary tool that the gateway offers instead in the
// Responses format.
const gatewaySearch = "search_web"

// tool is one that the request offers.
type tool struct {
	name, namespace string

	// custom tools take free text.
	custom bool

	// hosted tools are run by the provider.
	hosted bool

	// encrypted names the parameters with `"encrypted": true` in their
	// schema. Codex marks those of its collaboration tools.
	encrypted []string
}

// toolsOf reads the tools in any format. Codex also adds some later, in items
// of the input.
func toolsOf(body gjson.Result) []tool {
	tools := readTools(body.Get("tools"), "")

	if input := body.Get("input"); input.IsArray() {
		for _, item := range input.Array() {
			if kind := item.Get("type").String(); kind == "additional_tools" || kind == "tool_search_output" {
				tools = append(tools, readTools(item.Get("tools"), "")...)
			}
		}
	}

	return tools
}

func readTools(list gjson.Result, namespace string) []tool {
	var tools []tool

	for _, entry := range list.Array() {
		kind := entry.Get("type").String()
		if kind == "namespace" {
			tools = append(tools, readTools(entry.Get("tools"), entry.Get("name").String())...)

			continue
		}

		definition := entry
		if function := entry.Get("function"); function.IsObject() {
			definition = function // Chat Completions
		}

		found := tool{name: definition.Get("name").String(), namespace: namespace, custom: kind == "custom" && !entry.Get("input_schema").Exists()}
		if strings.HasPrefix(kind, webSearch) {
			found.name, found.hosted = webSearch, true
		}

		definition.Get("parameters.properties").ForEach(func(name, schema gjson.Result) bool {
			if schema.Get("encrypted").Bool() {
				found.encrypted = append(found.encrypted, name.String())
			}

			return true
		})

		tools = append(tools, found)
	}

	return tools
}

// find returns the tool with this name.
func find(tools []tool, name string) (tool, bool) {
	for _, candidate := range tools {
		if candidate.name == name {
			return candidate, true
		}
	}

	return tool{name: name}, false
}
