package metric_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/spechtlabs/ai-gateway/pkg/state"
	"github.com/spechtlabs/ai-gateway/pkg/telemetry/metric"
)

// Alerts and autoscaling depend on these names.
func TestNames(t *testing.T) {
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")

	meters, metersErr := metric.New(t.Context(), nil)
	if metersErr != nil {
		t.Fatal(metersErr)
	}

	request, requestErr := meters.NewRequest()
	if requestErr != nil {
		t.Fatal(requestErr)
	}

	request.Begin(t.Context())
	request.Overhead(t.Context(), time.Millisecond)
	request.Finish(t.Context(), state.Event{Upstream: "a", Model: "m", Status: 200, Cost: 5, FirstByteMillis: 10, DurationMillis: 900, User: "someone", Client: "codex"})
	request.Finish(t.Context(), state.Event{Upstream: "a", Model: "m", Status: 200, Client: "somebodys-script"})
	request.Refuse(t.Context(), 429, "budget")
	request.Failover(t.Context(), "a", "b", "timeout")
	request.UpstreamError(t.Context(), "a", "timeout")

	if watchErr := meters.Watch("aigw_events_pending", "Events.", func() []metric.Value { return []metric.Value{{Number: 3}} }); watchErr != nil {
		t.Fatal(watchErr)
	}

	recorder := httptest.NewRecorder()
	meters.Handler().ServeHTTP(recorder, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/metrics", http.NoBody))

	for _, want := range []string{
		"aigw_open_requests 1", `aigw_requests_total{client="codex",model="m",status="200",upstream="a"} 1`, `aigw_requests_total{client="other",model="m",status="200",upstream="a"} 1`,
		"aigw_request_duration_seconds_count", `aigw_requests_refused_total{reason="budget",status="429"} 1`, "aigw_request_overhead_seconds_bucket", "aigw_first_byte_seconds_count",
		`aigw_upstream_errors_total{kind="timeout",upstream="a"} 1`, `aigw_failovers_total{from="a",reason="timeout",to="b"} 1`, `aigw_cost_micros_total{client="codex",model="m",upstream="a"} 5`, "aigw_events_pending 3",
	} {
		if !strings.Contains(recorder.Body.String(), want) {
			t.Errorf("%s is missing", want)
		}
	}

	if strings.Contains(recorder.Body.String(), "someone") || strings.Contains(recorder.Body.String(), "somebodys-script") {
		t.Error("a metric names a user")
	}

	if t.Failed() {
		t.Log(recorder.Body.String())
	}
}
