package translate_test

import (
	"strings"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/translate"
)

func TestDirections(t *testing.T) {
	t.Parallel()

	for _, direction := range []translate.Direction{
		{},
		{Client: protocol.FormatMessages, Upstream: protocol.FormatMessages},
		{Client: protocol.FormatSystemOne, Upstream: protocol.FormatMessages},
		{Client: protocol.FormatMessages, Upstream: protocol.FormatSystemOne},
	} {
		if _, problem := translate.NewRequest(direction, []byte(`{}`), translate.Options{}); problem == nil {
			t.Errorf("a request for %v is converted", direction)
		}

		if _, problem := translate.NewResponse(direction, translate.ResponseOptions{}); problem == nil {
			t.Errorf("an answer for %v is converted", direction)
		}
	}
}

// secret stands for content, which must not show up in errors.
const secret = "top-secret"

func TestRefusedRequests(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		client protocol.Format
		fields string
		want   string
	}{
		{"unknown field", protocol.FormatMessages, `"brand_new":"` + secret + `"`, "brand_new"},
		{"server tool", protocol.FormatMessages, `"tools":[{"type":"code_execution_20260120","name":"code_execution"}]`, "code_execution"},
		{"mcp servers", protocol.FormatMessages, `"mcp_servers":[{"name":"` + secret + `"}]`, "mcp_servers"},
		{"unknown block", protocol.FormatMessages, `"messages":[{"role":"user","content":[{"type":"hologram","data":"` + secret + `"}]}]`, "hologram"},
		{"file ID", protocol.FormatMessages, `"messages":[{"role":"user","content":[{"type":"image","source":{"type":"file","file_id":"` + secret + `"}}]}]`, "file"},
		{"bad role", protocol.FormatMessages, `"messages":[{"role":"` + secret + `","content":"x"}]`, "role"},
		{"tools added in the system prompt", protocol.FormatMessages, `"system":[{"type":"tool_addition","tools":[{"name":"` + secret + `","input_schema":{"type":"object"}}]}]`, "tool_addition"},
		{"tools added in a system message", protocol.FormatMessages, `"messages":[{"role":"user","content":"Hi."},{"role":"system","content":[{"type":"tool_addition","tools":[{"name":"` + secret + `","input_schema":{"type":"object"}}]}]}]`, "tool_addition"},
		{"unknown field", protocol.FormatResponses, `"brand_new":"` + secret + `"`, "brand_new"},
		{"previous response", protocol.FormatResponses, `"previous_response_id":"` + secret + `"`, "previous_response_id"},
		{"background", protocol.FormatResponses, `"background":true`, "background"},
		{"server tool", protocol.FormatResponses, `"tools":[{"type":"file_search","vector_store_ids":["` + secret + `"]}]`, "file_search"},
		{"compaction", protocol.FormatResponses, `"input":[{"type":"compaction","encrypted_content":"` + secret + `"}]`, "compaction"},
		{"unknown item", protocol.FormatResponses, `"input":[{"type":"hologram"}]`, "hologram"},
		{"a tool that takes a string", protocol.FormatResponses, `"tools":[{"type":"function","name":"` + secret + `","parameters":{"type":"string","description":"` + secret + `"}}]`, "`string`"},
		{"a tool that takes a list", protocol.FormatChat, `"tools":[{"type":"function","function":{"name":"` + secret + `","parameters":{"type":"array","items":{"type":"string"}}}}]`, "`array`"},
		{"a tool that takes one of several types", protocol.FormatChat, `"tools":[{"type":"function","function":{"name":"f","parameters":{"type":["object","null"]}}}]`, "a list of types"},
		{"a tool that takes a string", protocol.FormatMessages, `"tools":[{"name":"f","input_schema":{"type":"` + secret + `"}}]`, "another type"},
		{"unknown field", protocol.FormatChat, `"brand_new":"` + secret + `"`, "brand_new"},
		{"several answers", protocol.FormatChat, `"n":2`, `"n"`},
		{"logprobs", protocol.FormatChat, `"logprobs":true`, "logprobs"},
		{"audio", protocol.FormatChat, `"modalities":["text","audio"]`, "modalities"},
		{"audio input", protocol.FormatChat, `"messages":[{"role":"user","content":[{"type":"input_audio","input_audio":{"data":"` + secret + `"}}]}]`, "input_audio"},
		{"old functions", protocol.FormatChat, `"functions":[{"name":"` + secret + `"}]`, "functions"},
		{"unknown role", protocol.FormatChat, `"messages":[{"role":"function","content":"` + secret + `"}]`, "function"},
	}

	for _, test := range tests {
		t.Run(string(test.client)+"/"+test.name, func(t *testing.T) {
			t.Parallel()

			conversations := map[protocol.Format]string{
				protocol.FormatMessages:  `"max_tokens":10,"messages":[{"role":"user","content":"Hi."}]`,
				protocol.FormatResponses: `"input":"Hi."`,
				protocol.FormatChat:      `"messages":[{"role":"user","content":"Hi."}]`,
			}

			body := `{"model":"m",` + test.fields + `}`
			if !strings.HasPrefix(test.fields, `"messages"`) && !strings.HasPrefix(test.fields, `"input"`) {
				body = `{"model":"m",` + test.fields + `,` + conversations[test.client] + `}`
			}

			for _, upstream := range formats() {
				if upstream == test.client {
					continue
				}

				_, problem := translate.NewRequest(translate.Direction{Client: test.client, Upstream: upstream}, []byte(body), optionsFor(upstream))
				if problem == nil {
					t.Fatalf("converted to %s", upstream)
				}

				if !strings.Contains(problem.Error(), test.want) || len(problem.Advice()) == 0 {
					t.Errorf("the error is %q with the advice %q", problem.Error(), problem.Advice())
				}

				if strings.Contains(problem.Display(), secret) {
					t.Errorf("the error shows content: %s", problem.Display())
				}
			}
		})
	}
}

func TestErrorBody(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		client   protocol.Format
		upstream protocol.Format
		status   int
		body     string
		kind     string
		code     string
		message  string
	}{
		{
			"overloaded", protocol.FormatResponses, protocol.FormatMessages, 529,
			`{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`, "server_error", "server_is_overloaded", "Overloaded",
		},
		{
			"too long for Claude", protocol.FormatResponses, protocol.FormatMessages, 400,
			`{"type":"error","error":{"type":"invalid_request_error","message":"prompt is too long: 1000001 tokens > 1000000 maximum"}}`,
			"invalid_request_error", "context_length_exceeded", "prompt is too long: 1000001 tokens > 1000000 maximum",
		},
		{
			"bare message", protocol.FormatChat, protocol.FormatMessages, 429,
			`{"message":"Too many tokens, please wait."}`, "rate_limit_error", "rate_limit_exceeded", "Too many tokens, please wait.",
		},
		{
			"too long for GPT", protocol.FormatMessages, protocol.FormatResponses, 400,
			`{"error":{"type":"invalid_request_error","code":"context_length_exceeded","message":"Too long."}}`,
			"invalid_request_error", "", "prompt is too long: Too long.",
		},
		{
			"unknown deployment", protocol.FormatMessages, protocol.FormatChat, 404,
			`{"error":{"code":"DeploymentNotFound","message":"No such deployment."}}`, "not_found_error", "", "No such deployment.",
		},
		{
			"no JSON", protocol.FormatMessages, protocol.FormatResponses, 502,
			`<html>Bad Gateway</html>`, "api_error", "", "The model provider reported an error without a message.",
		},
		{
			"quota", protocol.FormatMessages, protocol.FormatResponses, 429,
			`{"error":{"type":"insufficient_quota","code":"insufficient_quota","message":"No credit."}}`, "billing_error", "", "No credit.",
		},
		{
			"between the OpenAI formats", protocol.FormatChat, protocol.FormatResponses, 401,
			`{"error":{"type":"invalid_request_error","code":"invalid_api_key","message":"Wrong key."}}`, "authentication_error", "invalid_api_key", "Wrong key.",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			got := translate.ErrorBody(translate.Direction{Client: test.client, Upstream: test.upstream}, test.status, []byte(test.body))
			problem := gjson.GetBytes(got, "error")

			if !gjson.ValidBytes(got) || problem.Get("type").String() != test.kind ||
				problem.Get("code").String() != test.code || problem.Get("message").String() != test.message {
				t.Errorf("got %s", got)
			}
		})
	}
}

func TestBrokenAnswers(t *testing.T) {
	t.Parallel()

	for _, client := range formats() {
		for _, upstream := range formats() {
			if client == upstream {
				continue
			}

			for _, body := range []string{``, `{`, `[]`, `{}`, `{"content":[{"type":"hologram"}]}`, `{"output":[{"type":"hologram"}]}`} {
				if _, wholeErr := newResponse(t, client, upstream).Whole([]byte(body)); wholeErr == nil {
					t.Errorf("%s to %s converts %q", upstream, client, body)
				}
			}

			checkEvents(t, client, newResponse(t, client, upstream).Close())
			checkEvents(t, client, stream(newResponse(t, client, upstream), []byte("data: {\n\ndata: {}\n\n"), 3))
		}
	}
}

// TestRepeatOutput checks the option for clients that read the final object.
func TestRepeatOutput(t *testing.T) {
	t.Parallel()

	content := `data: {"id":"c","choices":[{"index":0,"delta":{"content":"Hi."},"finish_reason":"stop"}]}` + "\n\ndata: [DONE]\n\n"

	for _, repeat := range []bool{false, true} {
		options := responseOptions(t, protocol.FormatResponses, protocol.FormatChat)
		options.RepeatOutput = repeat

		response, problem := translate.NewResponse(
			translate.Direction{Client: protocol.FormatResponses, Upstream: protocol.FormatChat}, options)
		if problem != nil {
			t.Fatal(problem)
		}

		events := parseEvents(t, stream(response, []byte(content), len(content)))

		text := gjson.Get(events[len(events)-1].data, "response.output.0.content.0.text").String()
		if (text == "Hi.") != repeat {
			t.Errorf("with repeat %t the output has %q", repeat, text)
		}
	}
}
