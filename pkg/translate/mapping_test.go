package translate_test

import (
	"slices"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/translate"
)

const (
	messages  = protocol.FormatMessages
	responses = protocol.FormatResponses
	chat      = protocol.FormatChat

	hello         = `"messages":[{"role":"user","content":"Hi."}]`
	functionTool  = `"tools":[{"type":"function","name":"f"}]`
	messagesTool  = `"tools":[{"name":"f","input_schema":{}}]`
	chatTool      = `"tools":[{"type":"function","function":{"name":"f"}}]`
	namespaceTool = `"tools":[{"type":"namespace","name":"mcp__files","tools":[{"type":"function","name":"read"}]}]`
)

// TestMapping checks single fields. An empty want means that the field is
// missing in the converted request.
func TestMapping(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		client   protocol.Format
		upstream protocol.Format
		model    string
		fields   string
		path     string
		want     string
		dropped  string
	}{
		{"default limit", responses, messages, "", `"input":"Hi."`, "max_tokens", "64000", ""},
		{"no limit", responses, chat, "", `"input":"Hi."`, "max_completion_tokens", "", ""},
		{"default temperature", chat, messages, "claude-haiku-4-5", `"temperature":1,` + hello, "temperature", "", ""},
		{"temperature for an old model", chat, messages, "claude-haiku-4-5", `"temperature":0.5,` + hello, "temperature", "0.5", ""},
		{"temperature for a new model", chat, messages, "claude-opus-5-5", `"temperature":0.5,` + hello, "temperature", "", "temperature"},
		{"temperature for GPT", messages, responses, "", `"temperature":0.5,` + hello, "temperature", "0.5", ""},

		{"effort", responses, messages, "", `"input":"Hi.","reasoning":{"effort":"high"}`, "output_config.effort", "high", ""},
		{"minimal effort", responses, messages, "", `"input":"Hi.","reasoning":{"effort":"minimal"}`, "output_config.effort", "low", ""},
		{"no effort", chat, messages, "", `"reasoning_effort":"none",` + hello, "output_config.effort", "low", "reasoning_effort"},
		{"effort of an old model", chat, messages, "us.anthropic.claude-haiku-4-5-20251001-v1:0", `"reasoning_effort":"high",` + hello, "output_config", "", "reasoning_effort"},
		{"xhigh on Opus 4.6", chat, messages, "claude-opus-4-6", `"reasoning_effort":"xhigh",` + hello, "output_config.effort", "high", "reasoning_effort"},
		{"later effort", responses, messages, "", `"reasoning":{"effort":"low"},"input":[{"role":"user","content":"Hi."},{"type":"configuration_update","reasoning":{"effort":"max"}}]`, "output_config.effort", "max", ""},
		{"effort of a turn", messages, responses, "", `"output_config":{"effort":"low"},"messages":[{"role":"user","content":"Hi."},{"role":"system","content":"x","output_config":{"effort":"high"}}]`, "reasoning.effort", "high", ""},
		{"thinking off", messages, responses, "", `"thinking":{"type":"disabled"},` + hello, "reasoning.effort", "low", "thinking"},
		{"small budget", messages, responses, "", `"thinking":{"type":"enabled","budget_tokens":2000},` + hello, "reasoning.effort", "low", "thinking.budget_tokens"},
		{"medium budget", messages, chat, "", `"thinking":{"type":"enabled","budget_tokens":10000},` + hello, "reasoning_effort", "medium", "thinking.budget_tokens"},
		{"large budget", messages, chat, "", `"thinking":{"type":"enabled","budget_tokens":32000},` + hello, "reasoning_effort", "high", "thinking.budget_tokens"},
		{"summary", messages, responses, "", `"thinking":{"type":"adaptive","display":"summarized"},` + hello, "reasoning.summary", "", "thinking.display"},

		{"the advisor", messages, responses, "", `"tools":[{"type":"advisor_20260301","name":"advisor","model":"m"},{"name":"f","input_schema":{}}],` + hello, "tools.#", "1", "tools[].advisor_20260301"},
		{
			"earlier advice", messages, chat, "",
			`"messages":[{"role":"user","content":"Hi."},{"role":"assistant","content":[{"type":"server_tool_use","id":"s1","name":"advisor","input":{}},` +
				`{"type":"advisor_tool_result","tool_use_id":"s1","content":{"type":"advisor_result","text":"x"}},{"type":"text","text":"Done."}]},{"role":"user","content":"Go on."}]`,
			"messages.1.content", "Done.", "messages[].content[].server_tool_use",
		},
		{"choice auto", messages, responses, "", messagesTool + `,"tool_choice":{"type":"auto"},` + hello, "tool_choice", "auto", ""},
		{"choice none", messages, chat, "", messagesTool + `,"tool_choice":{"type":"none"},` + hello, "tool_choice", "none", ""},
		{"choice any", messages, chat, "", messagesTool + `,"tool_choice":{"type":"any"},` + hello, "tool_choice", "required", ""},
		{"one tool for Responses", messages, responses, "", messagesTool + `,"tool_choice":{"type":"tool","name":"f"},` + hello, "tool_choice", `{"type":"function","name":"f"}`, ""},
		{"one tool for Chat", messages, chat, "", messagesTool + `,"tool_choice":{"type":"tool","name":"f"},` + hello, "tool_choice", `{"type":"function","function":{"name":"f"}}`, ""},
		{"one tool of Responses", responses, messages, "claude-haiku-5-5", functionTool + `,"input":"Hi.","tool_choice":{"type":"function","name":"f"}`, "tool_choice", `{"type":"tool","name":"f"}`, ""},
		{"one tool of Chat", chat, messages, "claude-opus-4-8", chatTool + `,"tool_choice":{"type":"function","function":{"name":"f"}},` + hello, "tool_choice.name", "f", ""},
		{"no parallel calls", responses, messages, "", functionTool + `,"input":"Hi.","parallel_tool_calls":false`, "tool_choice", `{"type":"auto","disable_parallel_tool_use":true}`, ""},

		{"namespace", responses, messages, "", namespaceTool + `,"input":"Hi."`, "tools.0.name", "mcp__files__read", ""},
		{"schema without a type", responses, messages, "", functionTool + `,"input":"Hi."`, "tools.0.input_schema.type", "object", ""},
		{"web search", responses, messages, "", `"input":"Hi.","tools":[{"type":"web_search","filters":{"allowed_domains":["example.com"]},"user_location":{"type":"approximate","country":"DE"}}]`, "tools.0.allowed_domains.0", "example.com", ""},

		{"JSON mode", chat, responses, "", `"response_format":{"type":"json_object"},` + hello, "text.format.type", "json_object", ""},
		{"schema", chat, responses, "", `"response_format":{"type":"json_schema","json_schema":{"name":"x","schema":{"type":"object"},"strict":true}},` + hello, "text.format.name", "x", ""},
		{"verbosity", chat, responses, "", `"verbosity":"low",` + hello, "text.verbosity", "low", ""},
		{"cache key", chat, responses, "", `"prompt_cache_key":"k",` + hello, "prompt_cache_key", "k", ""},

		{"stored answers", responses, messages, "", `"input":"Hi.","store":true`, "store", "", "store"},
		{"penalty", chat, responses, "", `"frequency_penalty":0.5,` + hello, "frequency_penalty", "", "frequency_penalty"},
		{"betas of an SDK", messages, responses, "", `"betas":["context-1m-2025-08-07"],` + hello, "betas", "", "betas"},
		{"betas for Bedrock", messages, chat, "", `"anthropic_beta":["context-1m-2025-08-07"],` + hello, "anthropic_beta", "", "anthropic_beta"},
		{"file", responses, messages, "", `"input":[{"role":"user","content":[{"type":"input_file","filename":"a.pdf","file_data":"data:application/pdf;base64,JVBERi0="}]}]`, "messages.0.content.0.source.media_type", "application/pdf", ""},
		{"text file", responses, messages, "", `"input":[{"role":"user","content":[{"type":"input_file","filename":"a.txt","file_data":"data:text/plain;base64,SGkh"}]}]`, "messages.0.content.0.source.data", "Hi!", ""},
		{"file by URL", messages, responses, "", `"messages":[{"role":"user","content":[{"type":"document","source":{"type":"url","url":"https://example.com/a.pdf"}}]}]`, "input.0.content.0.file_url", "https://example.com/a.pdf", ""},
		{"search result", messages, responses, "", `"messages":[{"role":"user","content":[{"type":"search_result","title":"T","source":"S","content":[{"type":"text","text":"x"}]}]}]`, "input.0.content.0.text", "T\n\nSource: S", ""},
		{"local shell", responses, messages, "", `"tools":[{"type":"local_shell"}],"input":[{"role":"user","content":"Hi."},{"type":"local_shell_call","call_id":"c","action":{"type":"exec","command":["ls"],"env":{}}},{"type":"local_shell_call_output","call_id":"c","output":"a"}]`, "messages.1.content.0.input.command.0", "ls", ""},
		{"system note for an old model", responses, messages, "claude-sonnet-4-6", `"input":[{"role":"user","content":"Hi."},{"role":"assistant","content":"Hi."},{"role":"developer","content":"Note."}]`, "messages.2.content.0.text", "<developer_message>\nNote.\n</developer_message>", ""},
		{"billing header", messages, responses, "", `"system":[{"type":"text","text":"x-anthropic-billing-header: v=1"},{"type":"text","text":"Be brief."}],` + hello, "input.0.content.0.text", "Be brief.", "system[].x-anthropic-billing-header"},
		{"foreign thinking", responses, messages, "", `"input":[{"role":"user","content":"Hi."},{"type":"reasoning","encrypted_content":"gAAAA","summary":[]},{"role":"assistant","content":"Hi."},{"role":"user","content":"Bye."}]`, "messages.1.content.0.type", "text", "input[].encrypted_content"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			options := optionsFor(test.upstream)
			options.Cache = false

			if test.model != "" {
				options.Model = test.model
			}

			converted, problem := translate.NewRequest(
				translate.Direction{Client: test.client, Upstream: test.upstream}, []byte(`{"model":"m",`+test.fields+`}`), options)
			if problem != nil {
				t.Fatal(problem)
			}

			if got := gjson.GetBytes(converted.Body, test.path).String(); got != test.want {
				t.Errorf("%s is %q, want %q\n%s", test.path, got, test.want, converted.Body)
			}

			if test.dropped == "" && len(converted.Dropped) > 0 || test.dropped != "" && !slices.Contains(converted.Dropped, test.dropped) {
				t.Errorf("dropped %q, want %q", converted.Dropped, test.dropped)
			}
		})
	}
}

// TestForcedCall checks that the newest Claude models get no request that
// they would refuse with a message the client can't understand.
func TestForcedCall(t *testing.T) {
	t.Parallel()

	body := []byte(`{"model":"m","input":"Hi.","tool_choice":"required",` + functionTool + `}`)

	for model, allowed := range map[string]bool{
		"claude-opus-5-5": false, "claude-sonnet-5-5": false, "claude-fable-5-1": false, "my-deployment": false,
		"claude-haiku-5-5": true, "claude-opus-5": true, "us.anthropic.claude-sonnet-4-6": true, "claude-3-5-sonnet-20241022": true,
	} {
		_, problem := translate.NewRequest(translate.Direction{Client: responses, Upstream: messages}, body, translate.Options{Model: model, DefaultMaxOutput: 10})
		if (problem == nil) != allowed {
			t.Errorf("%s: %v", model, problem)
		}
	}
}
