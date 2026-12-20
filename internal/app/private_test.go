package app

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// Elsewhere, `/metrics` was open to everybody who could reach the gateway.
// Here the address people use doesn't have it: the metrics name models and
// upstreams, and are for the scraper inside the cluster.
func TestMetricsAreNotOnThePublicAddress(t *testing.T) {
	t.Parallel()

	metrics := http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		_, _ = writer.Write([]byte("aigw_requests_total 1"))
	})

	cases := []struct {
		name       string
		publicURL  string
		host       string
		wantStatus int
	}{
		{name: "the public address", publicURL: "https://ai.example.com", host: "ai.example.com", wantStatus: http.StatusNotFound},
		{name: "the public address in capitals", publicURL: "https://ai.example.com", host: "AI.EXAMPLE.COM", wantStatus: http.StatusNotFound},
		{name: "the scraper inside the cluster", publicURL: "https://ai.example.com", host: "10.0.3.7:8080", wantStatus: http.StatusOK},
		{name: "the name of the service", publicURL: "https://ai.example.com", host: "aigw-serve.aigw.svc:8080", wantStatus: http.StatusOK},
		{name: "no public address set", host: "localhost:8080", wantStatus: http.StatusOK},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/metrics", http.NoBody)
			request.Host = tc.host

			recorder := httptest.NewRecorder()
			private(tc.publicURL, metrics).ServeHTTP(recorder, request)

			if recorder.Code != tc.wantStatus {
				t.Errorf("status = %d, want %d", recorder.Code, tc.wantStatus)
			}
		})
	}
}
