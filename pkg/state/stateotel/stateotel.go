// Package stateotel wraps the shared state with OpenTelemetry spans for the
// two steps of every request. The background calls stay untraced.
package stateotel

import (
	"context"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// Traced records spans for Start and Settle.
type Traced struct {
	state.Store

	tracer trace.Tracer
}

var _ state.Store = (*Traced)(nil)

// New wraps a store.
func New(inner state.Store, tracer trace.Tracer) *Traced {
	return &Traced{Store: inner, tracer: tracer}
}

// Start implements state.Store.
func (traced *Traced) Start(ctx context.Context, start state.Start) (state.Started, humane.Error) {
	spanCtx, span := traced.tracer.Start(ctx, "state start", trace.WithSpanKind(trace.SpanKindClient))
	defer span.End()

	started, startErr := traced.Store.Start(spanCtx, start)
	if startErr != nil {
		span.SetStatus(codes.Error, startErr.Error())

		return state.Started{}, humane.Wrap(startErr, "The request could not be started.", "See the cause.")
	}

	span.SetAttributes(attribute.String("aigw.verdict", string(started.Verdict)), attribute.Bool("aigw.degraded", started.Degraded))

	return started, nil
}

// Settle implements state.Store.
func (traced *Traced) Settle(ctx context.Context, settlement state.Settlement) humane.Error {
	spanCtx, span := traced.tracer.Start(ctx, "state settle", trace.WithSpanKind(trace.SpanKindClient))
	defer span.End()

	if settleErr := traced.Store.Settle(spanCtx, settlement); settleErr != nil {
		span.SetStatus(codes.Error, settleErr.Error())

		return humane.Wrap(settleErr, "The request could not be settled.", "See the cause.")
	}

	return nil
}
