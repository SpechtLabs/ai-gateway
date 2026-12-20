package endpoint_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/provider"
)

// discard is a client that throws the answer away, so that the benchmark
// measures the gateway and not the recorder.
type discard struct {
	header http.Header
}

func (writer *discard) Header() http.Header     { return writer.header }
func (*discard) Write(part []byte) (int, error) { return len(part), nil }
func (*discard) WriteHeader(int)                {}
func (*discard) Flush()                         {}

// conversation is a request of Claude Code after many turns, about 400 kB.
func conversation(model string) string {
	turn := `{"role":"user","content":[{"type":"text","text":"` + strings.Repeat("some code and \\\"text\\\" ", 180) + `"}]},`

	return `{"model":"` + model + `","stream":true,"max_tokens":64000,"messages":[` + strings.TrimSuffix(strings.Repeat(turn, 100), ",") + `]}`
}

// answerStream is a stream of 400 events, about what a long answer has.
func answerStream() string {
	return started + strings.Repeat(delta, 400) + ended
}

// BenchmarkRequestPath measures everything the gateway adds to a request
// that is forwarded in its own format: sign-in, parsing, the decision, the
// start in the shared state, the body for the provider, the stream to the
// client, reading the usage and the bill. The provider and the shared state
// answer at once, so the time is the gateway's own. In the last case the
// first provider is overloaded: the gateway reads its error, notes the call
// in the event, counts the failure and asks the second one.
func BenchmarkRequestPath(b *testing.B) {
	cases := []struct {
		name  string
		body  string
		moved bool

		// marked turns on cache markers for requests that set none.
		marked bool

		// betas are what the client asks for in its header, and make the
		// upstream one that reads them from the body.
		betas string
	}{
		{name: "short", body: prompt("opus", `,"stream":true,"max_tokens":100`)},
		{name: "long", body: conversation("opus")},
		{name: "moved", body: prompt("opus", `,"stream":true,"max_tokens":100`), moved: true},
		{name: "long with cache markers", body: conversation("opus"), marked: true},
		{name: "long with betas for Bedrock", body: conversation("opus"), betas: "context-1m-2025-08-07,interleaved-thinking-2025-05-14"},
	}

	stream := answerStream()

	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			answer := func(context.Context, provider.Call) (*provider.Response, humane.Error) {
				return &provider.Response{Status: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(stream))}, nil
			}
			first := answer
			if tc.moved {
				first = respond(529, "application/json", `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`)
			}

			fleet := newFleet(first, answer, func(settings *config.Config) {
				upstream := settings.Upstreams["a"]
				upstream.PromptCache.Inject = &tc.marked

				if tc.betas != "" {
					upstream.Type = config.UpstreamBedrock
				}

				settings.Upstreams["a"] = upstream
			})

			b.SetBytes(int64(len(tc.body) + len(stream)))
			b.ReportAllocs()

			for b.Loop() {
				request := httptest.NewRequestWithContext(b.Context(), http.MethodPost, "/v1/messages", strings.NewReader(tc.body))
				request.Header.Set("Authorization", "Bearer eva")

				if tc.betas != "" {
					request.Header.Set("Anthropic-Beta", tc.betas)
				}

				fleet.handler.ServeHTTP(&discard{header: http.Header{}}, request)
			}

			if settled := len(fleet.store.Settlements()); settled != b.N {
				b.Fatalf("%d of %d requests were billed", settled, b.N)
			}
		})
	}
}
