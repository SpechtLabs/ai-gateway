package endpoint_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/spechtlabs/ai-gateway/pkg/mcp/endpoint"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/rpc"
)

// marker stands for what a person puts into a tool: it may be in no span.
const marker = "MARKER-7f3a-in-an-argument"

// Every message of a client leaves one span that says who asked which
// server for what and how it ended, and nothing of what was said.
func TestASpanForEveryMessage(t *testing.T) {
	t.Parallel()

	call := `"name":"echo","arguments":{"text":"` + marker + `"}`

	cases := []struct {
		name           string
		server, method string
		params         string
		combined       bool
		wantName       string
		wantStatus     int
		want           map[string]string
	}{
		{
			name: "a tool call", server: "modern", method: rpc.MethodToolsCall, params: call,
			wantName: "tools/call echo", wantStatus: http.StatusOK,
			want: map[string]string{"mcp.method.name": "tools/call", "gen_ai.tool.name": "echo", "gen_ai.operation.name": "execute_tool", "aigw.mcp.server": "modern", "aigw.user": "mock:eva", "mcp.protocol.version": rpc.Stateless, "aigw.mcp.combined": "false"},
		},
		{
			name: "a list", server: "legacy", method: rpc.MethodToolsList,
			wantName: "tools/list", wantStatus: http.StatusOK,
			want: map[string]string{"mcp.method.name": "tools/list", "aigw.mcp.server": "legacy", "gen_ai.tool.name": ""},
		},
		{
			name: "a server that can't be reached", server: "gone", method: rpc.MethodToolsCall, params: call,
			wantName: "tools/call echo", wantStatus: http.StatusBadGateway,
			want: map[string]string{"aigw.mcp.server": "gone", "error.type": "502"},
		},
		{
			name: "a call at the combined address", method: rpc.MethodToolsCall, params: `"name":"modern_echo","arguments":{"text":"` + marker + `"}`, combined: true,
			wantName: "tools/call echo", wantStatus: http.StatusOK,
			want: map[string]string{"aigw.mcp.server": "modern", "aigw.mcp.combined": "true", "gen_ai.tool.name": "echo"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			recorder := tracetest.NewSpanRecorder()
			provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
			built := newStackWith(t, 0, endpoint.WithTracer(provider.Tracer("test")))

			before := time.Now()

			var status int
			if tc.combined {
				status, _, _ = built.sendAll(t, "", evaToken, modernHeader(tc.method), modernBody(tc.method, tc.params))
			} else {
				status, _, _ = built.send(t, tc.server, evaToken, modernHeader(tc.method), modernBody(tc.method, tc.params))
			}

			if status != tc.wantStatus {
				t.Fatalf("status %d, want %d", status, tc.wantStatus)
			}

			spans := recorder.Ended()
			if len(spans) != 1 {
				t.Fatalf("%d spans, want 1", len(spans))
			}

			span := spans[0]
			if span.Name() != tc.wantName {
				t.Errorf("name %q, want %q", span.Name(), tc.wantName)
			}

			if span.Parent().IsValid() || span.StartTime().Before(before) || !span.EndTime().After(span.StartTime()) {
				t.Errorf("parent %v, from %s to %s", span.Parent().IsValid(), span.StartTime(), span.EndTime())
			}

			if failed := span.Status().Code == codes.Error; failed != (tc.wantStatus >= http.StatusBadRequest) {
				t.Errorf("status of the span: %v", span.Status())
			}

			got := map[attribute.Key]string{}
			for _, pair := range span.Attributes() {
				got[pair.Key] = pair.Value.String()
			}

			for key, want := range tc.want {
				if got[attribute.Key(key)] != want {
					t.Errorf("%s = %q, want %q", key, got[attribute.Key(key)], want)
				}
			}

			if got["http.response.status_code"] != fmt.Sprint(tc.wantStatus) {
				t.Errorf("status code %q", got["http.response.status_code"])
			}

			if everything := fmt.Sprint(span.Name(), got, span.Events()); strings.Contains(everything, marker) {
				t.Errorf("the argument is in the span: %s", everything)
			}
		})
	}
}

// A request that was refused before its message was read leaves no span.
func TestNoSpanWithoutASignIn(t *testing.T) {
	t.Parallel()

	recorder := tracetest.NewSpanRecorder()
	built := newStackWith(t, 0, endpoint.WithTracer(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder)).Tracer("test")))

	if status, _, _ := built.send(t, "modern", "", modernHeader(rpc.MethodToolsList), modernBody(rpc.MethodToolsList, "")); status != http.StatusUnauthorized {
		t.Fatalf("status %d", status)
	}

	if spans := recorder.Ended(); len(spans) != 0 {
		t.Errorf("%d spans", len(spans))
	}
}
