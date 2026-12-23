package endpoint_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/mcp/rpc"
)

// BenchmarkToolCall measures what the gateway adds to one tool call, with
// the fake server on the same machine.
func BenchmarkToolCall(b *testing.B) {
	cases := []struct {
		name   string
		server string
	}{
		{name: "modern to modern", server: "modern"},
		{name: "modern to older", server: "legacy"},
	}

	for _, bc := range cases {
		b.Run(bc.name, func(b *testing.B) {
			built := newStack(b)
			body := modernBody(rpc.MethodToolsCall, `"name":"echo","arguments":{"text":"hello"}`)
			handler := built.gateway.Config.Handler

			b.ReportAllocs()

			for b.Loop() {
				request := httptest.NewRequest(http.MethodPost, "/mcp/"+bc.server, strings.NewReader(body))
				request.Header.Set("Authorization", "Bearer "+evaToken)
				request.Header.Set(rpc.HeaderVersion, rpc.Stateless)

				recorder := httptest.NewRecorder()
				handler.ServeHTTP(recorder, request)

				if recorder.Code != http.StatusOK {
					b.Fatalf("status %d: %s", recorder.Code, recorder.Body)
				}

				_, _ = io.Copy(io.Discard, recorder.Body)
			}
		})
	}
}
