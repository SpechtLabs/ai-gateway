package codecs_test

import (
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/metering/cost"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/protocol/chat"
	"github.com/spechtlabs/ai-gateway/pkg/protocol/codecs"
)

func TestParse(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name       string
		format     protocol.Format
		body       string
		wantStores string
		wantOthers string
		wantError  string
	}{
		{name: "responses", format: protocol.FormatResponses, body: `{"model":"a","input":"x","tools":[{"type":"function"},{"type":"web_search"}],"store":false}`},
		{name: "responses, unknown field", format: protocol.FormatResponses, body: `{"model":"a","new":1,"tools":[{"type":"mcp"}]}`, wantStores: "mcp new"},
		{name: "responses, model in a field", format: protocol.FormatResponses, body: `{"model":"a","helper":{"model":"b"}}`, wantOthers: "b", wantStores: "helper"},
		{name: "responses, model in the conversation", format: protocol.FormatResponses, body: `{"model":"a","input":[{"arguments":{"model":"b"}}]}`},
		{name: "responses, stored", format: protocol.FormatResponses, body: `{"model":"a","previous_response_id":"x"}`, wantError: "previous_response_id"},
		{name: "responses, null is nothing", format: protocol.FormatResponses, body: `{"model":"a","previous_response_id":null}`, wantStores: "previous_response_id"},
		{name: "responses, background", format: protocol.FormatResponses, body: `{"model":"a","background":true}`, wantError: "Background"},
		{name: "responses, fast", format: protocol.FormatResponses, body: `{"model":"a","service_tier":"priority"}`, wantError: "service tier"},
		{name: "responses, paid tool", format: protocol.FormatResponses, body: `{"model":"a","tools":[{"type":"code_interpreter"}]}`, wantError: "no price"},
		{name: "responses, hosted shell", format: protocol.FormatResponses, body: `{"model":"a","tools":[{"type":"shell","environment":{"type":"container_auto"}}]}`, wantError: "no price"},
		{name: "responses, local shell", format: protocol.FormatResponses, body: `{"model":"a","tools":[{"type":"shell","environment":{"type":"local"}}]}`},
		{name: "chat", format: protocol.FormatChat, body: `{"model":"a","messages":[]}`},
		{name: "chat, search", format: protocol.FormatChat, body: `{"model":"a","web_search_options":{}}`, wantError: "no price"},
		{name: "decision", format: protocol.FormatSystemOne, body: `{"model":"a","state":{"model":"x"},"questions":{}}`},
		{name: "decision, stream", format: protocol.FormatSystemOne, body: `{"model":"a","stream":true}`, wantError: "stream"},
		{name: "two models", format: protocol.FormatChat, body: `{"model":"a","model":"b"}`, wantError: "twice"},
		{name: "no model", format: protocol.FormatResponses, body: `{}`, wantError: "no `model`"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			request, parseErr := codecs.For(tc.format).Parse([]byte(tc.body))
			if tc.wantError != "" {
				if parseErr == nil || !strings.Contains(parseErr.Error(), tc.wantError) {
					t.Fatalf("error = %v, want %q", parseErr, tc.wantError)
				}

				return
			}

			if parseErr != nil {
				t.Fatal(parseErr)
			}

			if stores, others := strings.Join(request.Stores, " "), strings.Join(request.OtherModels, " "); stores != tc.wantStores || others != tc.wantOthers || request.Model != "a" {
				t.Errorf("stores %q and others %q, want %q and %q", stores, others, tc.wantStores, tc.wantOthers)
			}
		})
	}
}

func TestMeter(t *testing.T) {
	t.Parallel()

	const (
		responsesUsage = `"usage":{"input_tokens":100,"input_tokens_details":{"cached_tokens":60,"cache_write_tokens":10},"output_tokens":20}`
		chatUsage      = `"usage":{"prompt_tokens":100,"prompt_tokens_details":{"cached_tokens":60},"completion_tokens":5,"total_tokens":120}`
	)

	cases := []struct {
		name         string
		format       protocol.Format
		stream       string
		whole        string
		want         cost.Usage
		wantComplete bool
	}{
		{name: "responses", format: protocol.FormatResponses, whole: `{"output":[{"type":"web_search_call","action":{"type":"search"}},{"type":"web_search_call","action":{"type":"open_page"}}],` + responsesUsage + `}`, want: cost.Usage{Input: 30, CacheRead: 60, CacheWrite: 10, Output: 20, WebSearches: 1}, wantComplete: true},
		{name: "responses stream", format: protocol.FormatResponses, stream: "data: {\"type\":\"response.output_text.delta\",\"delta\":\"12345678\"}\n\ndata: {\"type\":\"response.completed\",\"response\":{" + responsesUsage + "}}\n\n", want: cost.Usage{Input: 30, CacheRead: 60, CacheWrite: 10, Output: 20}, wantComplete: true},
		{name: "responses broke off", format: protocol.FormatResponses, stream: "data: {\"type\":\"response.reasoning_summary_text.delta\",\"delta\":\"12345678\"}\n\n", want: cost.Usage{Output: 2}},
		{name: "chat, reasoning not in the completion", format: protocol.FormatChat, whole: `{` + chatUsage + `}`, want: cost.Usage{Input: 40, CacheRead: 60, Output: 20}, wantComplete: true},
		{name: "chat stream", format: protocol.FormatChat, stream: "data: {\"choices\":[{\"delta\":{\"content\":\"1234\"}}]}\n\ndata: {\"choices\":[]," + chatUsage + "}\n\ndata: [DONE]\n\n", want: cost.Usage{Input: 40, CacheRead: 60, Output: 20}, wantComplete: true},
		{name: "chat broke off", format: protocol.FormatChat, stream: "data: {\"choices\":[{\"delta\":{\"content\":\"1234\",\"tool_calls\":[{\"function\":{\"arguments\":\"1234\"}}]}}]}\n\n", want: cost.Usage{Output: 2}},
		{name: "decision", format: protocol.FormatSystemOne, whole: `{"usage":{"input_tokens":3,"output_tokens":1}}`, want: cost.Usage{Input: 3, Output: 1}, wantComplete: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			meter := codecs.For(tc.format).NewMeter()
			if tc.whole != "" {
				meter.Whole([]byte(tc.whole))
			}

			for part := range slices.Chunk([]byte(tc.stream), 7) {
				meter.Feed(part)
			}

			if got, complete := meter.Usage(); got != tc.want || complete != tc.wantComplete {
				t.Errorf("usage = %+v, %t, want %+v, %t", got, complete, tc.want, tc.wantComplete)
			}
		})
	}
}

// Every format says the same in its own words.
func TestErrors(t *testing.T) {
	t.Parallel()

	failure := protocol.Failure{Status: 429, RequestID: "req_1", Final: true, Budget: true, RetryAfter: 1500 * time.Millisecond, Problem: humane.New("Your budget is used up.", "Wait until Monday.")}

	for format, path := range map[protocol.Format]string{protocol.FormatMessages: "error.type=rate_limit_error", protocol.FormatResponses: "error.code=insufficient_quota", protocol.FormatChat: "error.code=insufficient_quota"} {
		recorder := httptest.NewRecorder()
		codecs.For(format).WriteError(recorder, failure)

		name, want, _ := strings.Cut(path, "=")
		body := recorder.Body.String()

		if recorder.Code != 429 || gjson.Get(body, name).String() != want || gjson.Get(body, "error.message").String() != "Your budget is used up. Wait until Monday." {
			t.Errorf("%s: %d %s", format, recorder.Code, body)
		}

		if recorder.Header().Get("X-Should-Retry") != "false" || recorder.Header().Get("Retry-After") != "2" {
			t.Errorf("%s: headers = %v", format, recorder.Header())
		}

		event := string(codecs.For(format).StreamError(failure))
		if data := event[strings.Index(event, "data: ")+6:]; !gjson.Valid(data) || !strings.HasSuffix(event, "\n\n") {
			t.Errorf("%s: stream error = %q", format, event)
		}
	}
}

func TestUsageFilter(t *testing.T) {
	t.Parallel()

	const first, usage, last = "data: {\"choices\":[{\"delta\":{}}],\"usage\":null}\n\n", "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":1}}\n\n", "data: [DONE]\n\n"

	for _, size := range []int{1, 10, 1000} {
		filter := &chat.UsageFilter{}

		var got []byte
		for part := range slices.Chunk([]byte(first+usage+last), size) {
			got = append(got, filter.Feed(part)...)
		}

		if got = append(got, filter.Close()...); string(got) != first+last {
			t.Errorf("in pieces of %d: %q", size, got)
		}
	}
}

// Every format says what went wrong in the same header and the same field,
// and leaves the fields alone that its clients already read.
func TestErrorsCarryTheGatewaysCode(t *testing.T) {
	t.Parallel()

	failure := protocol.Failure{
		Status: 429, Budget: true, Final: true, Code: protocol.CodeBudget, RequestID: "request-1",
		Problem: humane.New("Your budget is used up.", "Ask an administrator."),
	}

	cases := []struct {
		format     protocol.Format
		wantType   string
		wantCode   string
		wantStream string
	}{
		{format: protocol.FormatMessages, wantType: "rate_limit_error", wantStream: "error.aigw_code"},
		{format: protocol.FormatResponses, wantType: "insufficient_quota", wantCode: "insufficient_quota", wantStream: "response.error.aigw_code"},
		{format: protocol.FormatChat, wantType: "insufficient_quota", wantCode: "insufficient_quota", wantStream: "error.aigw_code"},
		{format: protocol.FormatSystemOne, wantType: "insufficient_quota", wantCode: "insufficient_quota"},
	}

	for _, tc := range cases {
		t.Run(string(tc.format), func(t *testing.T) {
			t.Parallel()

			recorder := httptest.NewRecorder()
			codecs.For(tc.format).WriteError(recorder, failure)

			body := recorder.Body.String()
			if got := recorder.Header().Get(protocol.ErrorHeader); got != "budget_exhausted" {
				t.Errorf("header = %q", got)
			}

			if got := gjson.Get(body, "error.aigw_code").String(); got != "budget_exhausted" {
				t.Errorf("code in %s = %q", body, got)
			}

			if kind, code := gjson.Get(body, "error.type").String(), gjson.Get(body, "error.code").String(); kind != tc.wantType || code != tc.wantCode {
				t.Errorf("type %q and code %q, want %q and %q: the clients of this format read them", kind, code, tc.wantType, tc.wantCode)
			}

			if tc.wantStream == "" {
				return
			}

			event := string(codecs.For(tc.format).StreamError(failure))
			data := event[strings.Index(event, "data: ")+len("data: "):]

			if got := gjson.Get(data, tc.wantStream).String(); got != "budget_exhausted" {
				t.Errorf("code in the stream event %s = %q", event, got)
			}
		})
	}
}
