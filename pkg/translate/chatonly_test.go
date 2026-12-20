package translate_test

import (
	"strings"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/translate"
)

// TestToolsForChatOnlyModels covers the tools of coding agents on a provider
// that only has Chat Completions, such as Grok on Oracle Cloud. Every tool has
// to arrive as a function, and a schema arrives as the client wrote it.
func TestToolsForChatOnlyModels(t *testing.T) {
	t.Parallel()

	const nested = `{"type":"object","$defs":{"edit":{"type":"object","properties":{"path":{"type":"string","pattern":"^[^\\u0000]+$"},"lines":{"type":"array","items":{"anyOf":[{"type":"integer","minimum":1},{"type":"null"}]}}},"required":["path"],"additionalProperties":false}},"properties":{"edits":{"type":"array","minItems":1,"items":{"$ref":"#/$defs/edit"}},"mode":{"oneOf":[{"const":"dry"},{"enum":["apply","revert"]}]}},"required":["edits"]}`

	cases := []struct {
		name   string
		client string
		body   string
		tool   string
		schema string
	}{
		{
			name: "a nested schema of Claude Code", client: "messages", tool: "edit", schema: nested,
			body: `{"model":"m","max_tokens":10,"tools":[{"name":"edit","description":"Edits files.","input_schema":` + nested + `}],"messages":[{"role":"user","content":"Hi."}]}`,
		},
		{
			name: "a nested schema of Codex", client: "responses", tool: "edit", schema: nested,
			body: `{"model":"m","tools":[{"type":"function","name":"edit","parameters":` + nested + `}],"input":"Hi."}`,
		},
		{
			name: "a tool of Codex that takes plain text", client: "responses", tool: "apply_patch",
			body: `{"model":"m","tools":[{"type":"custom","name":"apply_patch","description":"Patches files.","format":{"type":"grammar","syntax":"lark","definition":"start: /.+/"}}],"input":"Hi."}`,
		},
		{
			name: "the local shell of Codex", client: "responses", tool: "local_shell",
			body: `{"model":"m","tools":[{"type":"local_shell"}],"input":"Hi."}`,
		},
		{
			name: "tools in a namespace", client: "responses", tool: "mcp__files__read",
			body: `{"model":"m","tools":[{"type":"namespace","name":"mcp__files","tools":[{"type":"function","name":"read"}]}],"input":"Hi."}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			client := messages
			if tc.client == "responses" {
				client = responses
			}

			converted, problem := translate.NewRequest(translate.Direction{Client: client, Upstream: chat}, []byte(tc.body), optionsFor(chat))
			if problem != nil {
				t.Fatal(problem.Display())
			}

			tool := gjson.GetBytes(converted.Body, "tools.0")
			if tool.Get("type").String() != "function" || tool.Get("function.name").String() != tc.tool {
				t.Fatalf("the tool is %s", tool.Raw)
			}

			schema := tool.Get("function.parameters")
			if schema.Get("type").String() != "object" || (tc.schema != "" && schema.Raw != tc.schema) {
				t.Errorf("the schema is %s", schema.Raw)
			}
		})
	}
}

// TestProviderToolForChatOnlyModels pins what happens to a tool only Claude
// knows how to describe: the client reads which tool it was and what to do,
// before any provider is called.
func TestProviderToolForChatOnlyModels(t *testing.T) {
	t.Parallel()

	body := `{"model":"m","max_tokens":10,"tools":[{"type":"bash_20250124","name":"bash"}],"messages":[{"role":"user","content":"Hi."}]}`

	_, problem := translate.NewRequest(translate.Direction{Client: messages, Upstream: chat}, []byte(body), optionsFor(chat))
	if problem == nil || !strings.Contains(problem.Error(), `"bash_20250124"`) || len(problem.Advice()) == 0 {
		t.Fatalf("the refusal is %v", problem)
	}
}
