package execute

import (
	"net/http"
	"testing"
	"time"

	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

func TestKindOf(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		status int
		aws    string
		body   string
		want   state.FailureKind
	}{
		{name: "a rate limit", status: 429, want: state.FailureRateLimit},
		{name: "a slow request", status: 408, want: state.FailureTimeout},
		{name: "a broken provider", status: 503, want: state.FailureServer},
		{name: "Anthropic is busy", status: 529, want: state.FailureServer},
		{name: "a refused login", status: 403, want: state.FailureAuth},
		{name: "the model failed behind Bedrock", status: 424, aws: "ModelErrorException", want: state.FailureServer},
		{name: "a conflict the vendors' SDKs retry", status: 409, want: state.FailureServer},
		{name: "Bedrock throttles with a 400", status: 400, aws: "ThrottlingException:http://internal.amazon.com/coral/com.amazon.bedrock/", want: state.FailureRateLimit},
		{name: "Bedrock's model isn't ready", status: 429, aws: "ModelNotReadyException", want: state.FailureServer},
		{name: "Bedrock's signature ran out", status: 400, aws: "RequestExpired", want: state.FailureAuth},
		{name: "Bedrock has the model behind the other path", status: 400, body: `{"message":"model a isn't supported on this route"}`, want: state.FailureAuth},
		{name: "Bedrock's model took too long", status: 400, aws: "ModelTimeoutException", want: state.FailureTimeout},
		{name: "Bedrock denies the role", status: 400, aws: "AccessDeniedException", want: state.FailureAuth},
		{name: "Bedrock refuses the request", status: 400, aws: "ValidationException", body: `{"message":"max_tokens: must be at least 1"}`},
		{name: "Bedrock wants an inference profile", status: 400, aws: "ValidationException", want: state.FailureAuth,
			body: `{"message":"Invocation of model ID anthropic.claude with on-demand throughput isn’t supported. Retry your request with the ID or ARN of an inference profile."}`},
		{name: "Bedrock doesn't know the model", status: 400, aws: "ValidationException", body: `{"message":"The provided model identifier is invalid."}`, want: state.FailureAuth},
		{name: "Anthropic's type in the body", status: 400, body: `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`, want: state.FailureServer},
		{name: "Foundry's deployment has another API", status: 400, want: state.FailureAuth,
			body: `{"error":{"code":"OperationNotSupported","message":"The chatCompletion operation does not work with the specified model."}}`},
		{name: "a filtered prompt", status: 400, body: `{"error":{"code":"content_filter","message":"The response was filtered."}}`},
		{name: "a parameter the model doesn't take", status: 400, body: `{"error":{"type":"invalid_request_error","code":"unsupported_parameter","message":"Unsupported parameter"}}`},
		{name: "too large", status: 413, body: `{"error":{"type":"request_too_large"}}`},
		{name: "no body", status: 422},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			header := http.Header{}
			if tc.aws != "" {
				header.Set(awsErrorHeader, tc.aws)
			}

			if got := kindOf(tc.status, header, []byte(tc.body)); got != tc.want {
				t.Errorf("kindOf(%d, %q, %s) = %q, want %q", tc.status, tc.aws, tc.body, got, tc.want)
			}
		})
	}
}

func TestRetryHint(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)

	cases := []struct {
		name   string
		header map[string]string
		want   time.Duration
	}{
		{name: "nothing"},
		{name: "seconds", header: map[string]string{"Retry-After": "3"}, want: 3 * time.Second},
		{name: "a fraction", header: map[string]string{"Retry-After": "0.5"}, want: 500 * time.Millisecond},
		{name: "a date", header: map[string]string{"Retry-After": "Wed, 23 Dec 2026 10:00:07 GMT"}, want: 7 * time.Second},
		{name: "a date that has passed", header: map[string]string{"Retry-After": "Wed, 23 Dec 2026 09:00:00 GMT"}},
		{name: "milliseconds win", header: map[string]string{"Retry-After": "1", "Retry-After-Ms": "250"}, want: 250 * time.Millisecond},
		{name: "Azure's milliseconds", header: map[string]string{"X-Ms-Retry-After-Ms": "1500"}, want: 1500 * time.Millisecond},
		{name: "nonsense", header: map[string]string{"Retry-After": "soon"}},
		{name: "negative", header: map[string]string{"Retry-After": "-4"}},
		{name: "a year", header: map[string]string{"Retry-After": "31536000"}, want: maxHintedWait},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			header := http.Header{}
			for name, value := range tc.header {
				header.Set(name, value)
			}

			if got := retryHint(header, now); got != tc.want {
				t.Errorf("retryHint(%v) = %s, want %s", tc.header, got, tc.want)
			}
		})
	}
}

func TestStartsFailed(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		format protocol.Format
		first  string
		want   string
	}{
		{name: "Anthropic is busy", format: protocol.FormatMessages, first: "event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"overloaded_error\"}}\n\n", want: "overloaded_error"},
		{name: "an error without a type", format: protocol.FormatMessages, first: "event: error\ndata: {}\n\n", want: "error"},
		{name: "Anthropic begins", format: protocol.FormatMessages, first: "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":3}}}\n\n"},
		{name: "Responses fails at once", format: protocol.FormatResponses, want: "rate_limit_exceeded",
			first: "event: response.created\ndata: {\"type\":\"response.created\",\"response\":{}}\n\n" +
				"event: response.failed\ndata: {\"type\":\"response.failed\",\"response\":{\"error\":{\"code\":\"rate_limit_exceeded\"}}}\n\n"},
		{name: "Responses reports an error", format: protocol.FormatResponses, first: "event: error\ndata: {\"type\":\"error\",\"code\":\"server_error\"}\n\n", want: "server_error"},
		{name: "Responses begins", format: protocol.FormatResponses, first: "event: response.created\ndata: {\"type\":\"response.created\",\"response\":{}}\n\n"},
		{name: "Chat Completions fails at once", format: protocol.FormatChat, first: "data: {\"error\":{\"type\":\"server_error\",\"message\":\"busy\"}}\n\n", want: "server_error"},
		{name: "Chat Completions fails after it said something", format: protocol.FormatChat,
			first: "data: {\"choices\":[{\"delta\":{\"content\":\"Half an answer that is long enough to count.\"}}]}\n\ndata: {\"error\":{\"type\":\"server_error\"}}\n\n"},
		{name: "Chat Completions begins", format: protocol.FormatChat, first: "data: {\"choices\":[{\"delta\":{\"role\":\"assistant\"}}]}\n\n"},
		{name: "half an event", format: protocol.FormatChat, first: "data: {\"err"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := startsFailed(tc.format, []byte(tc.first)); got != tc.want {
				t.Errorf("startsFailed(%s, %q) = %q, want %q", tc.format, tc.first, got, tc.want)
			}
		})
	}
}

// Every stream pays for the look at its first bytes.
func BenchmarkStartsFailed(b *testing.B) {
	first := []byte("event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_1\",\"role\":\"assistant\",\"content\":[],\"usage\":{\"input_tokens\":1200,\"output_tokens\":1}}}\n\n" +
		"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n")

	b.ReportAllocs()

	for b.Loop() {
		if startsFailed(protocol.FormatMessages, first) != "" {
			b.Fatal("a good start counts as failed")
		}
	}
}
