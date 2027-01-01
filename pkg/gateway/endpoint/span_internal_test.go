package endpoint

import (
	"context"
	"testing"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// The span names the provider and the program with the words of the
// OpenTelemetry conventions for generative AI, and leaves out what it
// doesn't know.
func TestSpanNamesProviderAndAgent(t *testing.T) {
	t.Parallel()

	handler := &Handler{upstreams: map[string]config.UpstreamType{
		"direct": config.UpstreamAnthropic, "aws": config.UpstreamBedrock, "azure": config.UpstreamFoundry,
		"oci": config.UpstreamOracle, "vercel": config.UpstreamVercel, "fake": config.UpstreamMock, "new": "unheard-of",
	}}

	cases := []struct {
		name     string
		event    state.Event
		provider string
		agent    string
	}{
		{name: "anthropic", event: state.Event{Upstream: "direct", Client: "claude"}, provider: "anthropic", agent: "claude"},
		{name: "bedrock", event: state.Event{Upstream: "aws", Client: "codex", Agent: "Explore"}, provider: "aws.bedrock", agent: "Explore"},
		{name: "foundry", event: state.Event{Upstream: "azure"}, provider: "azure.ai.inference"},
		{name: "oracle", event: state.Event{Upstream: "oci"}, provider: "oracle_cloud.generative_ai"},
		{name: "vercel", event: state.Event{Upstream: "vercel"}, provider: "vercel"},
		{name: "mock", event: state.Event{Upstream: "fake"}, provider: "mock"},
		{name: "a kind without a name", event: state.Event{Upstream: "new"}},
		{name: "refused before any upstream", event: state.Event{Client: "claude"}, agent: "claude"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			spans := tracetest.NewSpanRecorder()
			_, span := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans)).Tracer("test").Start(context.Background(), "request")

			handler.annotate(span, tc.event)
			span.End()

			written := map[string]string{}
			for _, entry := range spans.Ended()[0].Attributes() {
				written[string(entry.Key)] = entry.Value.AsString()
			}

			for key, want := range map[string]string{"gen_ai.provider.name": tc.provider, "gen_ai.agent.name": tc.agent} {
				if got, found := written[key]; got != want || found != (want != "") {
					t.Errorf("%s = %q (set: %t), want %q", key, got, found, want)
				}
			}
		})
	}
}
