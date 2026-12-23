package metric

import (
	"context"
	"slices"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"go.opentelemetry.io/otel/attribute"
	otelmetric "go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/metric/noop"

	"github.com/spechtlabs/ai-gateway/pkg/identity/client"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// Request holds the metrics of the request path.
type Request struct {
	open      otelmetric.Int64UpDownCounter
	requests  otelmetric.Int64Counter
	overhead  otelmetric.Float64Histogram
	firstByte otelmetric.Float64Histogram
	duration  otelmetric.Float64Histogram
	errors    otelmetric.Int64Counter
	failovers otelmetric.Int64Counter
	spend     otelmetric.Int64Counter
	tokens    otelmetric.Int64Counter
	refused   otelmetric.Int64Counter
	degraded  otelmetric.Int64Counter
	unlisted  otelmetric.Int64Counter
	policy    otelmetric.Int64Counter
	rejected  otelmetric.Int64Counter

	toolCalls    otelmetric.Int64Counter
	toolDuration otelmetric.Float64Histogram
	toolUnlisted otelmetric.Int64Counter
}

// NewRequest creates the metrics of the request path.
func (meters *Meters) NewRequest() (*Request, humane.Error) {
	return newRequest(meters.meter)
}

// Discard returns metrics that nobody reads, for tests.
func Discard() *Request {
	request, _ := newRequest(noop.NewMeterProvider().Meter(scope))

	return request
}

func newRequest(meter otelmetric.Meter) (*Request, humane.Error) {
	request := &Request{}

	var problems []error

	count := func(target *otelmetric.Int64Counter, name, description string) {
		counter, createErr := meter.Int64Counter(name, otelmetric.WithDescription(description))
		*target = counter

		problems = append(problems, createErr)
	}
	measure := func(target *otelmetric.Float64Histogram, name, description string, bounds ...float64) {
		histogram, createErr := meter.Float64Histogram(name, otelmetric.WithDescription(description), otelmetric.WithUnit("s"), otelmetric.WithExplicitBucketBoundaries(bounds...))
		*target = histogram

		problems = append(problems, createErr)
	}

	open, openErr := meter.Int64UpDownCounter("aigw_open_requests", otelmetric.WithDescription("Requests in flight on this replica."))
	request.open = open

	problems = append(problems, openErr)

	count(&request.requests, "aigw_requests", "Finished requests.")
	count(&request.errors, "aigw_upstream_errors", "Failed calls to upstreams.")
	count(&request.failovers, "aigw_failovers", "Requests that moved to another upstream.")
	count(&request.spend, "aigw_cost_micros", "Spend in millionths of a US dollar.")
	count(&request.tokens, "aigw_tokens", "Tokens by kind.")
	count(&request.refused, "aigw_requests_refused", "Requests that were refused before any upstream was called.")
	count(&request.degraded, "aigw_requests_degraded", "Requests decided without Redis.")
	count(&request.unlisted, "aigw_refusal_records_dropped", "Records of refused requests that were lost on the way to Redis.")
	count(&request.policy, "aigw_policy_errors", "Policies that could not be evaluated. Those requests are refused.")
	count(&request.rejected, "aigw_encrypted_content_rejected", "Encrypted content an upstream refused although the gateway had checked it.")
	count(&request.toolCalls, "aigw_mcp_tool_calls", "Calls of tools of MCP servers, by server and by what the gateway decided.")
	count(&request.toolUnlisted, "aigw_mcp_call_records_dropped", "Records of tool calls that were lost on the way to Redis.")
	measure(&request.toolDuration, "aigw_mcp_tool_call_duration", "Time until the last byte of the answer to a tool call.", 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2, 5, 10, 30, 60, 120, 300)
	measure(&request.overhead, "aigw_request_overhead", "Time the gateway adds before it calls the upstream.", 0.001, 0.0025, 0.005, 0.01, 0.015, 0.025, 0.05, 0.1, 0.25, 1)
	measure(&request.firstByte, "aigw_first_byte", "Time until the upstream answers.", 0.1, 0.25, 0.5, 1, 2, 5, 10, 30, 60, 120, 300)
	measure(&request.duration, "aigw_request_duration", "Time until the last byte of an answer.", 0.5, 1, 2, 5, 10, 20, 30, 60, 120, 300, 600, 1800)

	return request, wrap(problems...)
}

// Begin counts an open request. Call the result at its end.
func (request *Request) Begin(ctx context.Context) func() {
	request.open.Add(ctx, 1)

	return func() { request.open.Add(context.WithoutCancel(ctx), -1) }
}

// Overhead records the time before the first call.
func (request *Request) Overhead(ctx context.Context, taken time.Duration) {
	request.overhead.Record(ctx, taken.Seconds())
}

// Finish counts a finished request.
func (request *Request) Finish(ctx context.Context, event state.Event) {
	place := []attribute.KeyValue{attribute.String("upstream", event.Upstream), attribute.String("model", event.Model)}
	at := otelmetric.WithAttributes(place...)
	from := otelmetric.WithAttributes(attribute.String("client", Client(event.Client)))

	request.requests.Add(ctx, 1, at, from, otelmetric.WithAttributes(attribute.Int("status", event.Status)))
	request.spend.Add(ctx, int64(event.Cost), at, from)

	if event.FirstByteMillis > 0 {
		request.firstByte.Record(ctx, float64(event.FirstByteMillis)/1000, at)
	}

	if event.DurationMillis > 0 {
		request.duration.Record(ctx, float64(event.DurationMillis)/1000, at)
	}

	for kind, tokens := range map[string]int64{
		"input": event.Usage.Input, "output": event.Usage.Output, "cache_read": event.Usage.CacheRead, "cache_write": event.Usage.CacheWrite + event.Usage.CacheWrite1h,
	} {
		if tokens > 0 {
			request.tokens.Add(ctx, tokens, at, from, otelmetric.WithAttributes(attribute.String("kind", kind)))
		}
	}
}

// Refuse counts a request that never left the gateway. reason is one of a
// few words, such as `budget`.
func (request *Request) Refuse(ctx context.Context, status int, reason string) {
	request.refused.Add(ctx, 1, otelmetric.WithAttributes(attribute.Int("status", status), attribute.String("reason", reason)))
}

// Client names the program behind a request for a label. Programs name
// themselves, so every name the gateway doesn't know counts as `other`: a
// label must not have as many values as there are scripts.
func Client(name string) string {
	switch {
	case name == "":
		return "unknown"
	case slices.Contains(client.Names(), name):
		return name
	default:
		return "other"
	}
}

// UpstreamError counts a failed call.
func (request *Request) UpstreamError(ctx context.Context, upstream, kind string) {
	request.errors.Add(ctx, 1, otelmetric.WithAttributes(attribute.String("upstream", upstream), attribute.String("kind", kind)))
}

// Failover counts a request that moved.
func (request *Request) Failover(ctx context.Context, from, to, reason string) {
	request.failovers.Add(ctx, 1, otelmetric.WithAttributes(attribute.String("from", from), attribute.String("to", to), attribute.String("reason", reason)))
}

// Degraded counts a request that was decided without Redis.
func (request *Request) Degraded(ctx context.Context) { request.degraded.Add(ctx, 1) }

// RefusalDropped counts the record of a refused request that was lost on
// its way to Redis. The refusal itself is still counted.
func (request *Request) RefusalDropped(ctx context.Context) { request.unlisted.Add(ctx, 1) }

// ToolCall counts a call of a tool of an MCP server. The name of the tool
// is no label: a client chooses it, so nothing bounds how many there are.
func (request *Request) ToolCall(ctx context.Context, call state.ToolCall) {
	labels := otelmetric.WithAttributes(attribute.String("server", call.Server), attribute.String("decision", call.Decision))

	request.toolCalls.Add(ctx, 1, labels)
	request.toolDuration.Record(ctx, (time.Duration(call.DurationMillis) * time.Millisecond).Seconds(), labels)
}

// CallDropped counts the record of a tool call that was lost on its way
// to Redis. The call itself is still counted.
func (request *Request) CallDropped(ctx context.Context) { request.toolUnlisted.Add(ctx, 1) }

// PolicyError counts a policy that failed.
func (request *Request) PolicyError(ctx context.Context) { request.policy.Add(ctx, 1) }

// Rejected counts encrypted content that an upstream refused.
func (request *Request) Rejected(ctx context.Context, upstream string) {
	request.rejected.Add(ctx, 1, otelmetric.WithAttributes(attribute.String("upstream", upstream)))
}
