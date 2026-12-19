package convert_test

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/envelope"
	"github.com/spechtlabs/ai-gateway/pkg/envelope/convert"
	"github.com/spechtlabs/ai-gateway/pkg/envelope/keyring"
	"github.com/spechtlabs/ai-gateway/pkg/envelope/seal"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
)

const (
	lost    = "[The gateway moved this conversation to another provider, which can't read this encrypted message. Its content is lost. Ask the sender to repeat it if you need it.]"
	summary = `The earlier part of this conversation was compacted. This is a summary of it:\n\nWe fixed \"it\".`
)

func bedrock() envelope.Origin {
	return envelope.Origin{Upstream: "bedrock", Region: "us-east-1", Model: "gpt-6-1-sol"}
}

func foundry() envelope.Origin {
	return envelope.Origin{Upstream: "foundry", Region: "swedencentral", Model: "gpt-6-1-sol"}
}

func newSealer(keyIDs ...string) *seal.Sealer {
	keys := make([]keyring.Key, 0, len(keyIDs))
	for _, keyID := range keyIDs {
		keys = append(keys, keyring.Key{ID: keyID, Secret: bytes.Repeat([]byte(keyID[:1]), keyring.KeySize)})
	}

	return seal.New(keyring.New(keyIDs[0], keys))
}

func sealed(tb testing.TB, sealer *seal.Sealer, content seal.Content) string {
	tb.Helper()

	value, sealErr := sealer.Seal(content)
	if sealErr != nil {
		tb.Fatal(sealErr)
	}

	return value
}

// fill replaces the names of values in a template by sealed ones.
func fill(tb testing.TB, template string) string {
	tb.Helper()

	sealer := newSealer("k")
	value := sealed(tb, sealer, seal.Content{Origin: bedrock(), UserID: "eva", Payload: "gAAA-own"})

	return strings.NewReplacer(
		"<bedrock>", value,
		"<damaged>", value[:len(value)-4],
		"<removed key>", sealed(tb, newSealer("old"), seal.Content{Origin: bedrock(), UserID: "eva", Payload: "x"}),
		"<max>", sealed(tb, sealer, seal.Content{Origin: bedrock(), UserID: "max", Payload: "gAAA-max"}),
		"<foundry>", sealed(tb, sealer, seal.Content{Origin: foundry(), UserID: "eva", Payload: "gAAA-foreign"}),
		"<compaction>", sealed(tb, sealer, seal.Content{Origin: foundry(), UserID: "eva", Payload: "gAAA-c", Summary: `We fixed "it".`}),
		"<no summary>", sealed(tb, sealer, seal.Content{Origin: foundry(), UserID: "eva", Payload: "gAAA-c"}),
		"<gpt>", sealed(tb, sealer, seal.Content{Origin: bedrock(), UserID: "eva", Payload: "aigw.gpt.v1:gAAA"}),
		"<quotes>", sealed(tb, sealer, seal.Content{Origin: bedrock(), UserID: "eva", Payload: `a"b\c`}),
		"<lost>", lost,
		"<summary>", summary,
	).Replace(template)
}

type conversion struct {
	name       string
	format     protocol.Format
	body       string
	want       string
	report     string
	everything bool
	plain      bool
}

func TestRequest(t *testing.T) {
	t.Parallel()

	responses, messages, chat := protocol.FormatResponses, protocol.FormatMessages, protocol.FormatChat

	cases := []conversion{
		{name: "nothing to do", format: responses, body: `{"input": [ {"type":"message"} ]}`},
		{
			name: "own reasoning is opened and spaces stay", format: responses,
			body:   `{ "model" : "m", "input":[ {"type":"reasoning","id":"rs_1","summary":[],"encrypted_content": "<bedrock>" } ,{"a":"\u00e9<>"}] }`,
			want:   `{ "model" : "m", "input":[ {"type":"reasoning","id":"rs_1","summary":[],"encrypted_content": "gAAA-own" } ,{"a":"\u00e9<>"}] }`,
			report: "opened 1",
		},
		{
			name: "foreign reasoning without a summary goes", format: responses,
			body:   `{"input":[{"type":"message"}, {"type":"reasoning","summary":[ ],"encrypted_content":"<foundry>"}, {"type":"message"}]}`,
			want:   `{"input":[{"type":"message"}, {"type":"message"}]}`,
			report: "reasoning 1 origins 1",
		},
		{
			name: "foreign reasoning keeps its summary but not its ID", format: responses,
			body:   `{"input":[{"id":"rs_1","type":"reasoning","summary":[{"type":"summary_text","text":"Think"}],"encrypted_content":"<foundry>"}]}`,
			want:   `{"input":[{"type":"reasoning","summary":[{"type":"summary_text","text":"Think"}]}]}`,
			report: "reasoning 1 origins 1",
		},
		{
			name: "several at the start, in a row and at the end", format: responses,
			body:   `{"input":[{"type":"reasoning","encrypted_content":"a"},{"type":"reasoning","encrypted_content":"b"},{"n":1},{"type":"reasoning","encrypted_content":"c"},{"type":"reasoning","encrypted_content":"d"},{"n":2},{"type":"reasoning","encrypted_content":"e"}]}`,
			want:   `{"input":[{"n":1},{"n":2}]}`,
			report: "reasoning 5 foreign 5",
		},
		{
			name: "only reasoning", format: responses,
			body: `{"input":[ {"type":"reasoning","encrypted_content":"a"} ]}`, want: `{"input":[  ]}`, report: "reasoning 1 foreign 1",
		},
		{
			name: "null and empty values are no values", format: responses,
			body: `{"input":[{"type":"reasoning","encrypted_content":null},{"type":"context_compaction","encrypted_content":""}]}`,
		},
		{
			name: "LiteLLM session", format: responses,
			body:   `{"input":[{"type":"reasoning","id":"encitem_abc","summary":["s"],"encrypted_content":"litellm_enc:x"},{"type":"message","id":"encitem_def","role":"user"}]}`,
			want:   `{"input":[{"type":"reasoning","summary":["s"]},{"type":"message","role":"user"}]}`,
			report: "reasoning 1 foreign 1",
		},
		{
			name: "compaction becomes its summary", format: responses,
			body:   `{"input":[{"type":"compaction","id":"c","encrypted_content":"<compaction>"},{"type":"message"}]}`,
			want:   `{"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"<summary>"}]},{"type":"message"}]}`,
			report: "compactions 1 origins 1",
		},
		{
			name: "compaction under its other names", format: responses,
			body:   `{"input":[{"type":"compaction_summary","encrypted_content":"<compaction>"},{"type":"context_compaction","encrypted_content":"<compaction>"}]}`,
			want:   `{"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"<summary>"}]},{"type":"message","role":"user","content":[{"type":"input_text","text":"<summary>"}]}]}`,
			report: "compactions 2 origins 1",
		},
		{
			name: "agent message", format: responses,
			body:   `{"input":[{"type":"agent_message","author":"/root","recipient":"/root/a","content":[{"type":"input_text","text":"New task"},{"type":"encrypted_content","encrypted_content":"<foundry>"}]}]}`,
			want:   `{"input":[{"type":"agent_message","author":"/root","recipient":"/root/a","content":[{"type":"input_text","text":"New task"},{"type":"input_text","text":"<lost>"}]}]}`,
			report: "messages 1 origins 1",
		},
		{
			name: "own agent message", format: responses,
			body:   `{"input":[{"type":"agent_message","content":[{"type":"encrypted_content","encrypted_content":"<bedrock>"}]}]}`,
			want:   `{"input":[{"type":"agent_message","content":[{"type":"encrypted_content","encrypted_content":"gAAA-own"}]}]}`,
			report: "opened 1",
		},
		{
			name: "arguments of a call", format: responses,
			body:   `{"input":[{"type":"function_call","name":"spawn_agent","arguments":"{\"target\":\"/r\\u00e9\",\"message\":\"<bedrock>\"}"},{"type":"function_call","arguments":"{\"message\": \"<foundry>\", \"n\":1}"}]}`,
			want:   `{"input":[{"type":"function_call","name":"spawn_agent","arguments":"{\"target\":\"/r\\u00e9\",\"message\":\"gAAA-own\"}"},{"type":"function_call","arguments":"{\"message\": \"<lost>\", \"n\":1}"}]}`,
			report: "opened 1 arguments 1 origins 1",
		},
		{
			name: "argument that needs escaping twice", format: responses,
			body:   `{"input":[{"arguments":"{\"message\":\"<quotes>\"}"}]}`,
			want:   `{"input":[{"arguments":"{\"message\":\"a\\\"b\\\\c\"}"}]}`,
			report: "opened 1",
		},
		{
			name: "replay copies on other items are only removed", format: responses,
			body:   `{"input":[{"type":"message","encrypted_content":"<foundry>","role":"assistant"},{"type":"web_search_call","action":{},"encrypted_content":"<foundry>"}]}`,
			want:   `{"input":[{"type":"message","role":"assistant"},{"type":"web_search_call","action":{}}]}`,
			report: "other 2 origins 1",
		},
		{
			name: "unknown item, deeply nested", format: responses,
			body:   `{"input":[{"type":"new_thing","a":{"b":[{"c":{"encrypted_content":"<foundry>","d":1}}]},"blob":"<bedrock>"}]}`,
			want:   `{"input":[{"type":"new_thing","a":{"b":[{"c":{"d":1}}]},"blob":"gAAA-own"}]}`,
			report: "opened 1 other 1 origins 1",
		},
		{
			name: "tool result", format: responses,
			body:   `{"input":[{"type":"function_call_output","output":[{"type":"encrypted_content","encrypted_content":"raw"}]}]}`,
			want:   `{"input":[{"type":"function_call_output","output":[{"type":"input_text","text":"<lost>"}]}]}`,
			report: "messages 1 foreign 1",
		},
		{
			name: "damaged values and removed keys", format: responses,
			body:   `{"input":[{"type":"reasoning","encrypted_content":"<damaged>"},{"type":"reasoning","encrypted_content":"<removed key>"},{"n":1}]}`,
			want:   `{"input":[{"n":1}]}`,
			report: "reasoning 2 unreadable 2",
		},
		{
			name: "pasted into text, even from somebody else", format: responses,
			body: `{"input":[{"type":"message","content":[{"type":"input_text","text":"<max>"}]},{"type":"function_call_output","output":"see <foundry>"}]}`,
		},
		{
			name: "field names of the user's own tools", format: messages,
			body: `{"tools":[{"name":"t","input_schema":{"properties":{"encrypted_content":{"type":"string"}},"default":{"encrypted_content":"x"}}}],"metadata":{"encrypted_content":"x"}}`,
		},
		{
			name: "everything", format: responses, everything: true,
			body:   `{"input":[{"type":"reasoning","encrypted_content":"<bedrock>"},{"type":"compaction","encrypted_content":"<compaction>"}]}`,
			want:   `{"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"<summary>"}]}]}`,
			report: "reasoning 1 compactions 1 origins 2",
		},
		{
			name: "native thinking passes", format: messages,
			body: `{"messages":[{"role":"assistant","content":[{"type":"thinking","thinking":"t","signature":"EqQB"},{"type":"redacted_thinking","data":"EmwK"}]},{"role":"user","content":"encrypted_"}]}`,
		},
		{
			name: "everything includes native thinking", format: messages, everything: true,
			body:   `{"messages":[{"role":"user","content":"a"},{"role":"assistant","content":[{"type":"thinking","thinking":"t","signature":"EqQB"}]},{"role":"assistant","content":[{"type":"redacted_thinking","data":"EmwK"},{"type":"text","text":"b"}]}]}`,
			want:   `{"messages":[{"role":"user","content":"a"},{"role":"assistant","content":[{"type":"text","text":"b"}]}]}`,
			report: "reasoning 2",
		},
		{
			name: "reasoning of GPT in a Claude block", format: messages,
			body:   `{"messages":[{"role":"assistant","content":[{"type":"redacted_thinking","data":"<gpt>"},{"type":"redacted_thinking","data":"<foundry>"},{"type":"text","text":"x"}]}]}`,
			want:   `{"messages":[{"role":"assistant","content":[{"type":"redacted_thinking","data":"aigw.gpt.v1:gAAA"},{"type":"text","text":"x"}]}]}`,
			report: "opened 1 reasoning 1 origins 1",
		},
		{
			name: "web search", format: messages,
			body: `{"messages":[{"role":"assistant","content":[{"type":"server_tool_use","id":"s"},` +
				`{"type":"web_search_tool_result","tool_use_id":"s","content":[{"type":"web_search_result","url":"u","encrypted_content":"<bedrock>"},{"type":"web_search_result","url":"v","encrypted_content":"<foundry>"}]},` +
				`{"type":"text","text":"x","citations":[{"type":"web_search_result_location","url":"v","encrypted_index":"<foundry>"}]}]}]}`,
			want: `{"messages":[{"role":"assistant","content":[{"type":"server_tool_use","id":"s"},` +
				`{"type":"web_search_tool_result","tool_use_id":"s","content":{"type":"web_search_tool_result_error","error_code":"unavailable"}},` +
				`{"type":"text","text":"x","citations":[]}]}]}`,
			report: "opened 1 searches 1 citations 1 origins 1",
		},
		{
			name: "code execution", format: messages,
			body:   `{"messages":[{"content":[{"type":"code_execution_tool_result","content":{"type":"encrypted_code_execution_result","encrypted_stdout":"<foundry>"}}]}]}`,
			want:   `{"messages":[{"content":[{"type":"code_execution_tool_result","content":{"type":"code_execution_tool_result_error","error_code":"unavailable"}}]}]}`,
			report: "searches 1 origins 1",
		},
		{
			name: "compaction in Messages", format: messages,
			body:   `{"messages":[{"role":"assistant","content":[{"type":"compaction","encrypted_content":"<compaction>"}]},{"content":[{"type":"compaction","content":"readable","encrypted_content":"<foundry>"}]}]}`,
			want:   `{"messages":[{"role":"assistant","content":[{"type":"text","text":"<summary>"}]},{"content":[{"type":"compaction","content":"readable"}]}]}`,
			report: "compactions 1 other 1 origins 1",
		},
		{
			name: "Chat Completions", format: chat,
			body:   `{"messages":[{"role":"assistant","reasoning_details":[{"type":"reasoning.encrypted","data":"<foundry>"},{"type":"reasoning.encrypted","data":"<bedrock>"}],"tool_calls":[{"function":{"arguments":"{\"m\":\"<bedrock>\"}"}}]}]}`,
			want:   `{"messages":[{"role":"assistant","reasoning_details":[{"type":"reasoning.encrypted","data":"gAAA-own"}],"tool_calls":[{"function":{"arguments":"{\"m\":\"gAAA-own\"}"}}]}]}`,
			report: "opened 2 reasoning 1 origins 1",
		},
		{
			name: "markers of agent tools", format: responses, plain: true,
			body: `{"tools":[{"type":"namespace","name":"collaboration","tools":[{"type":"function","name":"send_message","parameters":{"type":"object","properties":{"target":{"type":"string"},"message":{"type":"string", "encrypted":true}}}}]},` +
				`{"type":"function","name":"other","parameters":{"properties":{"a":{"encrypted":true}}}}],` +
				`"input":[{"type":"additional_tools","tools":[{"type":"namespace","name":"collaboration","tools":[{"name":"spawn_agent","parameters":{"properties":{"encrypted":{"type":"boolean"},"message":{"encrypted":true,"type":"string"}}}}]}]}]}`,
			want: `{"tools":[{"type":"namespace","name":"collaboration","tools":[{"type":"function","name":"send_message","parameters":{"type":"object","properties":{"target":{"type":"string"},"message":{"type":"string"}}}}]},` +
				`{"type":"function","name":"other","parameters":{"properties":{"a":{"encrypted":true}}}}],` +
				`"input":[{"type":"additional_tools","tools":[{"type":"namespace","name":"collaboration","tools":[{"name":"spawn_agent","parameters":{"properties":{"encrypted":{"type":"boolean"},"message":{"type":"string"}}}}]}]}]}`,
			report: "plain 2",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			checkConversion(t, tc)
		})
	}
}

func checkConversion(t *testing.T, tc conversion) {
	t.Helper()

	body := []byte(fill(t, tc.body))
	original := slices.Clone(body)

	want := string(body)
	if tc.want != "" {
		want = fill(t, tc.want)
	}

	request := convert.Request{Format: tc.format, Body: body, UserID: "eva", Target: bedrock(), Everything: tc.everything, PlainArguments: tc.plain}

	converted, report, convertErr := convert.New(newSealer("k")).Request(request)
	if convertErr != nil {
		t.Fatal(convertErr)
	}

	if string(converted) != want {
		t.Errorf("converted\n got %s\nwant %s", converted, want)
	}

	if !gjson.ValidBytes(converted) {
		t.Error("the result is not valid JSON")
	}

	if got := describe(report); got != tc.report {
		t.Errorf("report = %q, want %q", got, tc.report)
	}

	if !bytes.Equal(body, original) {
		t.Error("the request body was changed in place")
	}

	again, _, _ := convert.New(newSealer("k")).Request(request)
	if !bytes.Equal(again, converted) {
		t.Error("the second conversion gave other bytes")
	}
}

// describe writes the counts that aren't zero.
func describe(report convert.Report) string {
	var words []string

	for _, entry := range []struct {
		name  string
		count int
	}{
		{"opened", report.Opened},
		{"reasoning", report.Reasoning},
		{"compactions", report.Compactions},
		{"messages", report.Messages},
		{"arguments", report.Arguments},
		{"searches", report.Searches},
		{"citations", report.Citations},
		{"other", report.Other},
		{"foreign", report.Foreign},
		{"unreadable", report.Unreadable},
		{"origins", len(report.Origins)},
		{"plain", len(report.PlainTools)},
	} {
		if entry.count > 0 {
			words = append(words, fmt.Sprintf("%s %d", entry.name, entry.count))
		}
	}

	return strings.Join(words, " ")
}

func TestRequestRefuses(t *testing.T) {
	t.Parallel()

	deep := strings.Repeat(`{"a":`, 300) + `{"encrypted_content":"x"}` + strings.Repeat("}", 300)

	cases := []struct {
		name  string
		body  string
		check func(problem error) bool
	}{
		{name: "compaction without a summary", body: `{"input":[{"type":"compaction","encrypted_content":"<no summary>"}]}`, check: is[*convert.CompactionError]},
		{name: "compaction from LiteLLM", body: `{"input":[{"type":"compaction","encrypted_content":"litellm_enc:x"}]}`, check: is[*convert.CompactionError]},
		{name: "reasoning of somebody else", body: `{"input":[{"type":"reasoning","encrypted_content":"<max>"}]}`, check: is[*seal.UserError]},
		{name: "argument of somebody else", body: `{"input":[{"arguments":"{\"a\":\"<max>\"}"}]}`, check: is[*seal.UserError]},
		{name: "too deep", body: deep, check: is[*convert.NestingError]},
		{name: "deep enough to overflow the stack", body: `{"encrypted_content":` + strings.Repeat("[", 32<<20), check: func(problem error) bool { return problem != nil }},
		{name: "no request", body: `{"type":"reasoning","encrypted_content":"x"}`, check: is[*convert.LeftoverError]},
		{name: "broken JSON", body: `{"encrypted_content":"x"`, check: func(problem error) bool { return problem != nil }},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			converted, _, convertErr := convert.New(newSealer("k")).Request(convert.Request{
				Format: protocol.FormatResponses, Body: []byte(fill(t, tc.body)), UserID: "eva", Target: bedrock(),
			})
			if convertErr == nil || !tc.check(convertErr) {
				t.Fatalf("Request = %T %v", convertErr, convertErr)
			}

			if converted != nil {
				t.Error("a refused request returned a body")
			}
		})
	}
}

func is[T error](problem error) bool {
	_, matches := errors.AsType[T](problem)

	return matches
}

// A conversation grows by one turn at a time. What was converted once has to
// come out the same in every later turn.
func TestEarlierTurnsKeepTheirBytes(t *testing.T) {
	t.Parallel()

	turns := []string{
		`{"type":"compaction","encrypted_content":"<compaction>"}`,
		`{"type":"reasoning","summary":["s"],"encrypted_content":"<foundry>"}`,
		`{"type":"function_call","arguments":"{\"message\":\"<foundry>\"}"}`,
		`{"type":"reasoning","summary":[],"encrypted_content":"<bedrock>"}`,
		`{"type":"message","role":"user"}`,
	}

	items := strings.Split(fill(t, strings.Join(turns, "\n")), "\n")
	converter := convert.New(newSealer("k"))
	previous := ""

	for count := 1; count <= len(items); count++ {
		converted, _, convertErr := converter.Request(convert.Request{
			Format: protocol.FormatResponses, Body: []byte(`{"input":[` + strings.Join(items[:count], ",") + `]}`), UserID: "eva", Target: bedrock(),
		})
		if convertErr != nil {
			t.Fatal(convertErr)
		}

		start := strings.TrimSuffix(string(converted), "]}")
		if !strings.HasPrefix(start, previous) {
			t.Errorf("turn %d changed the turns before it", count)
		}

		previous = start
	}
}

func TestBoundary(t *testing.T) {
	t.Parallel()

	origin, target := foundry(), bedrock()
	origin.Boundary, target.Boundary = "shared", "shared"

	value := sealed(t, newSealer("k"), seal.Content{Origin: origin, UserID: "eva", Payload: "gAAA"})
	body := `{"input":[{"type":"reasoning","encrypted_content":"` + value + `"}]}`

	converted, report, convertErr := convert.New(newSealer("k")).Request(convert.Request{
		Format: protocol.FormatResponses, Body: []byte(body), UserID: "eva", Target: target,
	})
	if convertErr != nil || report.Opened != 1 || !strings.Contains(string(converted), `"gAAA"`) {
		t.Errorf("Request = %s, %+v, %v", converted, report, convertErr)
	}
}

func TestRefused(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		status int
		body   string
		want   bool
	}{
		{name: "Azure", status: 400, body: `{"error":{"code":"invalid_encrypted_content","message":"The encrypted content gAAA... could not be verified."}}`, want: true},
		{name: "OpenAI message only", status: 400, body: `{"error":{"message":"The encrypted content for item rs_1 could not be verified. Reason: Encrypted content could not be decrypted or parsed."}}`, want: true},
		{name: "Bedrock", status: 400, body: `{"message":"invalid encrypted protected value"}`, want: true},
		{name: "Anthropic", status: 400, body: `{"type":"error","error":{"type":"invalid_request_error","message":"messages.1.content.0: Invalid ` + "`signature` in `thinking`" + ` block"}}`, want: true},
		{name: "Anthropic redacted", status: 400, body: `{"error":{"message":"messages.1.content.0: Invalid ` + "`data` in `redacted_thinking`" + ` block"}}`, want: true},
		{name: "another bad request", status: 400, body: `{"error":{"message":"max_tokens is required"}}`},
		{name: "rate limit", status: 429, body: `invalid_encrypted_content`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := convert.Refused(tc.status, []byte(tc.body)); got != tc.want {
				t.Errorf("Refused = %t, want %t", got, tc.want)
			}
		})
	}
}
