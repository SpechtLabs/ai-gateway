package convert

import (
	"slices"

	"github.com/tidwall/gjson"
)

// plainNamespace holds the tools with which Codex agents write to each
// other.
const plainNamespace = "collaboration"

// takesPlain reports whether Codex accepts a readable message from a tool.
//
// ToolCall::direct_source in codex-rs/core/src/tools/router.rs treats a call
// as readable if it is one of these three and comes with an empty
// `encrypted_function_args`. For every other tool it would pass our readable
// text on as if it were encrypted, so their markers stay.
func takesPlain(namespace, name string) bool {
	return namespace == plainNamespace && (name == "spawn_agent" || name == "send_message" || name == "followup_task")
}

// tools removes the markers from tool definitions. Codex sends them at the
// top level of a request, grouped by namespace, and inside items of type
// `additional_tools` and `tool_search_output`.
func (walker *walker) tools(list gjson.Result, namespace string, depth int) {
	if depth > maxDepth {
		walker.problem = newNestingError()

		return
	}

	for _, tool := range partsOf(list) {
		if !tool.value.IsObject() || !walker.wanted(tool.value) {
			continue
		}

		name := tool.value.Get("name").String()

		if nestedTools := valueOf(partsOf(tool.value), "tools"); nestedTools.IsArray() {
			walker.tools(nestedTools, name, depth+1)

			continue
		}

		if !takesPlain(namespace, name) {
			continue
		}

		before := len(walker.edits)
		walker.schema(valueOf(partsOf(tool.value), "parameters"), depth+1)

		if len(walker.edits) > before && !slices.Contains(walker.report.PlainTools, name) {
			walker.report.PlainTools = append(walker.report.PlainTools, name)
		}
	}
}

// schema removes `"encrypted": true` from a JSON schema. Responses only
// follows `properties` and `items` when it looks for the marker, see
// has_encrypted_arguments in codex-rs/tools/src/json_schema.rs.
func (walker *walker) schema(schema gjson.Result, depth int) {
	if depth > maxDepth {
		walker.problem = newNestingError()

		return
	}

	if !schema.IsObject() || !walker.wanted(schema) {
		return
	}

	members := partsOf(schema)
	removed := make([]bool, len(members))

	for index, member := range members {
		switch member.key {
		case "encrypted":
			removed[index] = member.value.Type == gjson.True
		case "items":
			walker.schema(member.value, depth+1)
		case "properties":
			for _, property := range partsOf(member.value) {
				walker.schema(property.value, depth+1)
			}
		}
	}

	walker.edits = append(walker.edits, removals(members, removed)...)
}
