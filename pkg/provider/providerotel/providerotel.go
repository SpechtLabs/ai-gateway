// Package providerotel wraps a provider with OpenTelemetry spans. They hold
// no content, only names and numbers.
package providerotel

import (
	"context"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/spechtlabs/ai-gateway/pkg/provider"
)

// Traced records a span for every call, up to the response headers.
type Traced struct {
	upstream string
	inner    provider.Provider
	tracer   trace.Tracer
}

var _ provider.Provider = (*Traced)(nil)

// New wraps the provider of an upstream.
func New(upstream string, inner provider.Provider, tracer trace.Tracer) *Traced {
	return &Traced{upstream: upstream, inner: inner, tracer: tracer}
}

// Call implements provider.Provider.
func (traced *Traced) Call(ctx context.Context, call provider.Call) (*provider.Response, humane.Error) {
	spanCtx, span := traced.tracer.Start(ctx, "upstream "+traced.upstream,
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(
			attribute.String("aigw.upstream", traced.upstream),
			attribute.String("aigw.retention", string(call.Clearance.Level())),
			attribute.Int("http.request.body.size", len(call.Body)),
		))
	defer span.End()

	response, callErr := traced.inner.Call(spanCtx, call)
	if callErr != nil {
		span.SetStatus(codes.Error, callErr.Error())

		return nil, humane.Wrap(callErr, "The provider call failed.", "See the cause.")
	}

	span.SetAttributes(attribute.Int("http.response.status_code", response.Status))

	if response.Status >= 400 {
		span.SetStatus(codes.Error, "the upstream refused the request")
	}

	return response, nil
}
