package endpoint_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// Elsewhere, spans were recorded twice, or the spans of requests that ran
// at the same time ended up in each other's traces. Here each request is
// one trace with one root, and every other span of it hangs below.
//
// The trace a client names is not joined, on purpose: anybody can send a
// `traceparent`, and a stranger's requests would then show up inside the
// traces of somebody else's system. The request ID ties the client's side
// to the gateway's instead. A provider gets none of the client's headers
// but the ones its client picks, which the tests of pkg/provider show.
func TestEveryRequestIsOneTrace(t *testing.T) {
	t.Parallel()

	const (
		requests = 24
		foreign  = "4bf92f3577b34da6a3ce929d0e0e4736"
	)

	gateway := newGateway(t, respond(200, "application/json", answered))

	var callers sync.WaitGroup
	for range requests {
		callers.Go(func() {
			request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/messages", strings.NewReader(prompt("opus", "")))
			request.Header.Set("Authorization", "Bearer engineer-"+tokenMarker)
			request.Header.Set("Traceparent", "00-"+foreign+"-00f067aa0ba902b7-01")

			gateway.handler.ServeHTTP(httptest.NewRecorder(), request)
		})
	}

	callers.Wait()

	roots, upstreams := map[string]int{}, map[string]int{}

	for _, span := range gateway.spans.GetSpans() {
		trace := span.SpanContext.TraceID().String()

		switch {
		case trace == foreign:
			t.Errorf("the span %q joined the trace the client named", span.Name)
		case !span.Parent.IsValid():
			roots[trace]++
		case span.Parent.TraceID() != span.SpanContext.TraceID():
			t.Errorf("the span %q is in another trace than its parent", span.Name)
		}

		if strings.HasPrefix(span.Name, "upstream ") {
			upstreams[trace]++
		}
	}

	if len(roots) != requests {
		t.Fatalf("%d traces for %d requests", len(roots), requests)
	}

	for trace, count := range roots {
		if count != 1 || upstreams[trace] != 1 {
			t.Errorf("trace %s has %d roots and %d calls to a provider, want one of each", trace, count, upstreams[trace])
		}
	}
}
