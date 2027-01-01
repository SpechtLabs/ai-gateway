package endpoint

import (
	"cmp"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// annotate adds the facts of a request to its span, with the names of the
// OpenTelemetry conventions for generative AI where they exist.
func (handler *Handler) annotate(span trace.Span, event state.Event) {
	// The program that asked, and its subagent where it named one. Without
	// either there is no name worth grouping by.
	if agent := cmp.Or(event.Agent, event.Client); agent != "" {
		span.SetAttributes(attribute.String("gen_ai.agent.name", agent))
	}

	if provider := providerName(handler.upstreams[event.Upstream]); provider != "" {
		span.SetAttributes(attribute.String("gen_ai.provider.name", provider))
	}

	findings := make([]string, 0, len(event.Findings))
	for _, finding := range event.Findings {
		findings = append(findings, finding.Decision+" "+finding.Reason+finding.Detector)
	}

	span.SetAttributes(
		attribute.String("gen_ai.operation.name", "chat"),
		attribute.String("gen_ai.request.model", event.RequestedModel),
		attribute.String("gen_ai.response.model", event.Model),
		attribute.String("gen_ai.conversation.id", event.Session),
		attribute.Int64("gen_ai.usage.input_tokens", event.Usage.TotalInput()),
		attribute.Int64("gen_ai.usage.output_tokens", event.Usage.Output),
		attribute.Int64("gen_ai.usage.cache_read.input_tokens", event.Usage.CacheRead),
		attribute.Int64("gen_ai.usage.cache_creation.input_tokens", event.Usage.CacheWrite+event.Usage.CacheWrite1h),
		attribute.Int("http.response.status_code", event.Status),
		attribute.String("aigw.request_id", event.RequestID),
		attribute.String("aigw.user", event.User),
		attribute.String("aigw.client", event.Client),
		attribute.String("aigw.agent", event.Agent),
		attribute.String("aigw.model", event.Model),
		attribute.String("aigw.upstream", event.Upstream),
		attribute.String("aigw.upstream_request_id", event.UpstreamRequestID),
		attribute.String("aigw.model_id", event.ModelID),
		attribute.String("aigw.retention", string(event.Retention)),
		attribute.Int("aigw.attempts", event.Attempts),
		attribute.Int("aigw.converted", event.Converted),
		attribute.StringSlice("aigw.dropped", event.Dropped),
		attribute.StringSlice("aigw.tags", event.Tags),
		attribute.StringSlice("aigw.findings", findings),
		attribute.String("aigw.error", event.Error),
		attribute.Int64("aigw.cost_micros", int64(event.Cost)),
		attribute.String("aigw.cost_kind", string(event.Kind)),
	)
}

// providerName returns what the OpenTelemetry conventions for generative AI
// call a kind of provider. Vercel and the mock have no name there, so they
// keep their own, which the conventions allow.
func providerName(kind config.UpstreamType) string {
	switch kind {
	case config.UpstreamAnthropic:
		return "anthropic"
	case config.UpstreamBedrock:
		return "aws.bedrock"
	case config.UpstreamFoundry:
		return "azure.ai.inference"
	case config.UpstreamOracle:
		return "oracle_cloud.generative_ai"
	case config.UpstreamVercel, config.UpstreamMock:
		return string(kind)
	}

	return ""
}
