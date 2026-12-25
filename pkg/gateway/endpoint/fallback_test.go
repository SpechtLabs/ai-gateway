package endpoint_test

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/provider"
)

const (
	declinedWhole = `{"type":"message","model":"x","content":[],"stop_reason":"refusal","stop_details":{"type":"refusal","category":"cyber","explanation":"No."},"usage":{"input_tokens":30,"output_tokens":0}}`
	answeredWhole = `{"type":"message","model":"x","content":[{"type":"text","text":"Start with bounds checks."}],"stop_reason":"end_turn","usage":{"input_tokens":20,"output_tokens":7}}`

	declinedStream = "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":30,\"output_tokens\":0}}}\n\n" +
		"event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"refusal\",\"stop_details\":{\"type\":\"refusal\",\"category\":\"cyber\"}},\"usage\":{\"output_tokens\":0}}\n\n" +
		"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"
	answeredStream = "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":20,\"output_tokens\":1}}}\n\n" +
		"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n" +
		"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"Start with bounds checks.\"}}\n\n" +
		"event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\n" +
		"event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":7}}\n\n" +
		"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"
)

// byModel answers each model in its own way: it declines, fails with a
// status, or answers.
func byModel(declining []string, failing map[string]int) answerFunc {
	return func(_ context.Context, call provider.Call) (*provider.Response, humane.Error) {
		kind, whole, stream := "application/json", answeredWhole, answeredStream

		for _, model := range declining {
			if call.ModelID == model {
				whole, stream = declinedWhole, declinedStream
			}
		}

		if status, fails := failing[call.ModelID]; fails {
			return &provider.Response{Status: status, Header: http.Header{"Content-Type": {kind}},
				Body: io.NopCloser(strings.NewReader(`{"type":"error","error":{"type":"invalid_request_error","message":"no"}}`))}, nil
		}

		body := whole
		if call.Stream {
			kind, body = "text/event-stream", stream
		}

		return &provider.Response{Status: http.StatusOK, Header: http.Header{"Content-Type": {kind}}, Body: io.NopCloser(strings.NewReader(body))}, nil
	}
}

// Bedrock and Foundry answer with the refusal where Anthropic's own API
// asks the next model of the list. The gateway asks it there.
func TestTheGatewayAsksTheNextModelAfterARefusal(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name      string
		kind      config.UpstreamType
		stream    bool
		declining []string
		failing   map[string]int
		wantCalls []string
		wantModel []string
		wantStop  string
		wantText  bool
	}{
		{name: "the first model answers", wantCalls: []string{"a-opus"}, wantStop: "end_turn", wantText: true},
		{name: "the second model answers", declining: []string{"a-opus"}, wantCalls: []string{"a-opus", "a-sonnet"}, wantModel: []string{"opus", "sonnet"}, wantStop: "end_turn", wantText: true},
		{
			name: "the second model answers a stream", stream: true, declining: []string{"a-opus"},
			wantCalls: []string{"a-opus", "a-sonnet"}, wantModel: []string{"opus", "sonnet"}, wantStop: "end_turn", wantText: true,
		},
		{
			name: "the third model answers", declining: []string{"a-opus", "a-sonnet"},
			wantCalls: []string{"a-opus", "a-sonnet", "a-haiku"}, wantModel: []string{"opus", "sonnet", "haiku"}, wantStop: "end_turn", wantText: true,
		},
		{
			name: "every model declines", stream: true, declining: []string{"a-opus", "a-sonnet", "a-haiku"},
			wantCalls: []string{"a-opus", "a-sonnet", "a-haiku"}, wantModel: []string{"opus", "sonnet", "haiku"}, wantStop: "refusal",
		},
		{
			// An error is no answer, so the client gets the refusal.
			name: "the second model fails", declining: []string{"a-opus"}, failing: map[string]int{"a-sonnet": 400},
			wantCalls: []string{"a-opus", "a-sonnet"}, wantStop: "refusal",
		},
		{
			name: "Anthropic's own API ran the list, so its refusal is final", kind: config.UpstreamAnthropic, declining: []string{"a-opus"},
			wantCalls: []string{"a-opus"}, wantStop: "refusal",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			fleet := newFleet(byModel(tc.declining, tc.failing), nil, func(settings *config.Config) {
				upstream := settings.Upstreams["a"]
				upstream.Type = tc.kind
				upstream.Models = append(upstream.Models, priced("sonnet", "a-sonnet"), priced("haiku", "a-haiku"))
				settings.Upstreams["a"] = upstream
				settings.Models = append(settings.Models, config.Model{Name: "sonnet"}, config.Model{Name: "haiku"})
			})

			more := `,"max_tokens":100,"fallbacks":[{"model":"sonnet","max_tokens":50},{"model":"haiku"}]`
			if tc.stream {
				more += `,"stream":true`
			}

			recorder := fleet.post(t.Context(), "/v1/messages", prompt("opus", more))
			if recorder.Code != http.StatusOK {
				t.Fatalf("answer = %d %s", recorder.Code, recorder.Body)
			}

			checkCalls(t, fleet, tc.kind, tc.wantCalls)

			answer := recorder.Body.String()
			handovers, stop, text := readAnswer(answer, tc.stream)

			if stop != tc.wantStop || text != tc.wantText {
				t.Errorf("stop reason %q, text %v in %s", stop, text, answer)
			}

			if len(handovers) != max(len(tc.wantModel)-1, 0) {
				t.Fatalf("%d handovers, want %d in %s", len(handovers), len(tc.wantModel)-1, answer)
			}

			for index, handover := range handovers {
				if handover.Get("from.model").String() != tc.wantModel[index] || handover.Get("to.model").String() != tc.wantModel[index+1] ||
					handover.Get("trigger.category").String() != "cyber" {
					t.Errorf("handover %d is %s", index, handover.Raw)
				}
			}

			// Each attempt is a request of its own in the usage.
			if settled := len(fleet.store.Settlements()); settled != len(tc.wantCalls) {
				t.Errorf("%d settlements, want %d", settled, len(tc.wantCalls))
			}

			if listed := len(recorder.Header().Values("X-Aigw-Fallback-Request-Id")); listed != len(tc.wantCalls)-1 {
				t.Errorf("%d further request IDs in the header, want %d", listed, len(tc.wantCalls)-1)
			}
		})
	}
}

func checkCalls(t *testing.T, fleet *fleet, kind config.UpstreamType, want []string) {
	t.Helper()

	calls := fleet.a.Calls()
	if len(calls) != len(want) {
		t.Fatalf("%d calls, want %d", len(calls), len(want))
	}

	for index, call := range calls {
		if call.ModelID != want[index] {
			t.Errorf("call %d went to %q, want %q", index, call.ModelID, want[index])
		}

		if gjson.GetBytes(call.Body, "fallbacks").Exists() != (kind == config.UpstreamAnthropic) {
			t.Errorf("the list in call %d: %s", index, call.Body)
		}

		// The first entry sets its own limit, the second one has none.
		if wantLimit := map[string]int64{"a-opus": 100, "a-sonnet": 50, "a-haiku": 100}[call.ModelID]; gjson.GetBytes(call.Body, "max_tokens").Int() != wantLimit {
			t.Errorf("call %d has max_tokens %s, want %d", index, gjson.GetBytes(call.Body, "max_tokens").Raw, wantLimit)
		}
	}
}

// readAnswer returns the handovers, the reason to stop, and whether the
// answer has text.
func readAnswer(answer string, stream bool) (handovers []gjson.Result, stop string, text bool) {
	if !stream {
		return gjson.Get(answer, `content.#(type=="fallback")#`).Array(), gjson.Get(answer, "stop_reason").String(), gjson.Get(answer, `content.#(type=="text")`).Exists()
	}

	for event := range strings.SplitSeq(answer, "\n\n") {
		_, data, _ := strings.Cut(event, "data: ")

		if block := gjson.Get(data, "content_block"); block.Get("type").String() == "fallback" {
			handovers = append(handovers, block)
		}

		if reason := gjson.Get(data, "delta.stop_reason").String(); reason != "" {
			stop = reason
		}

		text = text || gjson.Get(data, "delta.type").String() == "text_delta"
	}

	return handovers, stop, text
}
