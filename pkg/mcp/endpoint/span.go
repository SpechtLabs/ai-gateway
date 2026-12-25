package endpoint

import (
	"net/http"
	"strconv"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/spechtlabs/ai-gateway/pkg/mcp/rpc"
)

// WithTracer records one span for every message of a client. Without it
// nothing is recorded.
func WithTracer(tracer trace.Tracer) Option {
	return func(handler *Handler) { handler.tracer = tracer }
}

// spanName is the name of a span until the message is read.
const spanName = "MCP"

// begin starts the span of one message, from the moment its request
// arrived. It is the root of its trace: what a client says about a trace
// of its own is not taken over, as on the inference API.
func (handler *Handler) begin(request *http.Request, started time.Time) (*http.Request, trace.Span) {
	ctx, span := handler.tracer.Start(request.Context(), spanName, trace.WithNewRoot(), trace.WithSpanKind(trace.SpanKindServer), trace.WithTimestamp(started))

	return request.WithContext(ctx), span
}

// annotate adds the facts of a request to its span, with the names of the
// OpenTelemetry conventions for MCP where they exist. Arguments of tools
// and their results never go here: only who asked which server for what,
// and how it ended.
// https://opentelemetry.io/docs/specs/semconv/gen-ai/mcp/
func annotate(span trace.Span, passing exchange, user string, combined bool, status int) {
	method, name := passing.message.Method, rpc.Name(passing.message)

	// The conventions name a span after the method and what it is for.
	span.SetName(method)
	if name != "" {
		span.SetName(method + " " + name)
	}

	span.SetAttributes(
		attribute.String("mcp.method.name", method),
		attribute.String("mcp.protocol.version", passing.era.version),
		attribute.Int("http.response.status_code", status),
		attribute.String("aigw.user", user),
		attribute.String("aigw.mcp.server", passing.key),
		attribute.Bool("aigw.mcp.combined", combined),
		attribute.Bool("aigw.mcp.ended", passing.opening.ended()),
	)

	if method == rpc.MethodToolsCall {
		span.SetAttributes(attribute.String("gen_ai.operation.name", "execute_tool"), attribute.String("gen_ai.tool.name", name))
	}

	if status >= http.StatusBadRequest {
		span.SetStatus(codes.Error, http.StatusText(status))
		span.SetAttributes(attribute.String("error.type", strconv.Itoa(status)))
	}
}
