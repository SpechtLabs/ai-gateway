package anthropic_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/metering/cost"
	"github.com/spechtlabs/ai-gateway/pkg/protocol/anthropic"
	"github.com/spechtlabs/ai-gateway/pkg/protocol/scan"
)

func TestParseRequest(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name, body string
		wantOthers []string
		wantError  string
	}{
		{name: "plain", body: `{"model":"a","messages":[]}`},
		{name: "fallbacks", body: `{"model":"a","fallbacks":[{"model":"b"},{"model":"c"}]}`, wantOthers: []string{"b", "c"}},
		{name: "advisor tool", body: `{"model":"a","tools":[{"type":"advisor","model":"b"}]}`, wantOthers: []string{"b"}},
		{name: "unknown nested field", body: `{"model":"a","new_feature":{"deep":[{"model":"b"}]}}`, wantOthers: []string{"b"}},
		{name: "model in a tool schema", body: `{"model":"a","tools":[{"name":"x","input_schema":{"properties":{"model":{"type":"string"}}}}]}`},
		{name: "model in the conversation", body: `{"model":"a","messages":[{"role":"user","content":[{"type":"tool_use","input":{"model":"b"}}]}]}`},
		{name: "provider picks the fallback", body: `{"model":"a","fallbacks":"default"}`, wantError: "lets the provider choose"},
		{name: "fast mode", body: `{"model":"a","speed":"fast"}`, wantError: "Fast mode"},
		{name: "code execution", body: `{"model":"a","tools":[{"type":"code_execution_20250825"}]}`, wantError: "no price"},
		{name: "another region", body: `{"model":"a","inference_geo":"us"}`, wantError: "inference_geo"},
		{name: "two models", body: `{"model":"a","model":"b"}`, wantError: "twice"},
		{name: "two models, one escaped", body: `{"model":"a","model":"b"}`, wantError: "twice"},
		{name: "two models in a fallback", body: `{"model":"a","fallbacks":[{"model":"b","model":"c"}]}`, wantError: "twice"},
		{name: "two models in a tool", body: `{"model":"a","tools":[{"model":"b","model":"c"}]}`, wantError: "twice"},
		{name: "no model", body: `{}`, wantError: "no `model`"},
		{name: "a number as model", body: `{"model":1}`, wantError: "no `model`"},
		{name: "a list", body: `[]`, wantError: "not a JSON object"},
		{name: "broken", body: `{"model":`, wantError: "not valid JSON"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			request, parseErr := anthropic.Codec{}.Parse([]byte(tc.body))
			if tc.wantError != "" {
				if parseErr == nil || !strings.Contains(parseErr.Error(), tc.wantError) {
					t.Fatalf("error = %v, want %q", parseErr, tc.wantError)
				}

				return
			}

			if parseErr != nil {
				t.Fatal(parseErr)
			}

			if !slices.Equal(request.OtherModels, tc.wantOthers) {
				t.Errorf("other models = %v, want %v", request.OtherModels, tc.wantOthers)
			}
		})
	}
}

func TestStores(t *testing.T) {
	t.Parallel()

	for body, want := range map[string]string{
		`{"model":"a","messages":[],"tools":[{"name":"x"},{"type":"web_search_20250305"},{"type":"bash_20250124"},{"type":"advisor_20260301"}]}`: "",
		`{"model":"a","tools":[{"type":"web_search_20260209"}]}`:                                                                                 "web_search_20260209",
		`{"model":"a","thread":{"id":"x"},"mcp_servers":[],"tools":[{"type":"new_20300101"}]}`:                                                   "mcp_servers new_20300101 thread",
	} {
		request, parseErr := anthropic.Codec{}.Parse([]byte(body))
		if parseErr != nil {
			t.Fatal(parseErr)
		}

		if got := strings.Join(request.Stores, " "); got != want {
			t.Errorf("%s stores %q, want %q", body, got, want)
		}
	}
}

// Every byte outside of the model has to survive, or the provider's prompt
// cache misses.
func TestBodyFor(t *testing.T) {
	t.Parallel()

	body := `{ "max_tokens": 1.0,"messages":[{"content":"é <é> model"}],  "model" : "a" ,"x":1e3}`

	request, parseErr := anthropic.Codec{}.Parse([]byte(body))
	if parseErr != nil {
		t.Fatal(parseErr)
	}

	if got, want := string(request.Body.Edit(scan.Text("model", "b/c.d"))), strings.Replace(body, `"a"`, `"b/c.d"`, 1); got != want {
		t.Errorf("body = %s\nwant   %s", got, want)
	}

	if got := string(request.Body.Edit(scan.Text("model", "a"))); got != body {
		t.Errorf("the same model changed the body to %s", got)
	}
}

const streamed = "event: message_start\r\ndata: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":10,\"cache_read_input_tokens\":20,\"cache_creation_input_tokens\":7,\"cache_creation\":{\"ephemeral_5m_input_tokens\":3,\"ephemeral_1h_input_tokens\":4},\"output_tokens\":1}}}\r\n\r\n" +
	"data: {\"type\":\"content_block_delta\",\"delta\":{\"type\":\"text_delta\",\"text\":\"12345678\"}}\n\n" +
	"data: {\"type\":\"content_block_delta\",\"delta\":{\"type\":\"signature_delta\",\"signature\":\"long long long long\"}}\n\n" +
	"data: {\"type\":\"message_delta\",\"usage\":{\"output_tokens\":50}}\n\n" +
	"data: {\"type\":\"message_stop\"}\n\n"

func TestMeter(t *testing.T) {
	t.Parallel()

	full := cost.Usage{Input: 10, CacheRead: 20, CacheWrite: 3, CacheWrite1h: 4, Output: 50}
	partial := full
	partial.Output = 2 // eight letters

	cases := []struct {
		name         string
		until        string
		want         cost.Usage
		wantComplete bool
	}{
		{name: "whole stream", want: full, wantComplete: true},
		{name: "broke off", until: "data: {\"type\":\"message_delta\"", want: partial},
	}

	for _, tc := range cases {
		for _, size := range []int{1, 7, len(streamed)} {
			content := []byte(streamed)
			if tc.until != "" {
				content = content[:strings.Index(streamed, tc.until)]
			}

			meter := anthropic.Codec{}.NewMeter()
			for part := range slices.Chunk(content, size) {
				meter.Feed(part)
			}

			got, complete := meter.Usage()
			if got != tc.want || complete != tc.wantComplete {
				t.Errorf("%s in pieces of %d: usage = %+v, %t, want %+v, %t", tc.name, size, got, complete, tc.want, tc.wantComplete)
			}
		}
	}
}

func BenchmarkParseRequest(b *testing.B) {
	turn := `{"role":"user","content":[{"type":"text","text":"` + strings.Repeat("some code and \\\"text\\\" ", 180) + `"}]},`
	body := []byte(`{"model":"claude-opus-5-5","stream":true,"messages":[` + strings.TrimSuffix(strings.Repeat(turn, 100), ",") + `]}`)

	b.SetBytes(int64(len(body)))

	for b.Loop() {
		request, parseErr := anthropic.Codec{}.Parse(body)
		if parseErr != nil {
			b.Fatal(parseErr)
		}

		_ = request.Body.Edit(scan.Text("model", "anthropic/claude-opus-5.5"))
	}
}
