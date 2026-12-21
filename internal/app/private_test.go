package app

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/spechtlabs/ai-gateway/pkg/state/snapshot"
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
		forwarded  string
		wantStatus int
	}{
		{name: "the public address", publicURL: "https://ai.example.com", host: "ai.example.com", wantStatus: http.StatusNotFound},
		{name: "the public address in capitals", publicURL: "https://ai.example.com", host: "AI.EXAMPLE.COM", wantStatus: http.StatusNotFound},
		{name: "the public address with its port", publicURL: "https://ai.example.com", host: "ai.example.com:443", wantStatus: http.StatusNotFound},
		{name: "another name through the load balancer", publicURL: "https://ai.example.com", host: "x", forwarded: "203.0.113.7", wantStatus: http.StatusNotFound},
		{name: "an address through the load balancer", publicURL: "https://ai.example.com", host: "10.0.3.7:8080", forwarded: "203.0.113.7", wantStatus: http.StatusNotFound},
		{name: "a process on this machine", publicURL: "http://localhost:8080", host: "localhost:8080", wantStatus: http.StatusOK},
		{name: "the scraper inside the cluster", publicURL: "https://ai.example.com", host: "10.0.3.7:8080", wantStatus: http.StatusOK},
		{name: "the name of the service", publicURL: "https://ai.example.com", host: "aigw-serve.aigw.svc:8080", wantStatus: http.StatusOK},
		{name: "no public address set", host: "localhost:8080", wantStatus: http.StatusOK},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/metrics", http.NoBody)
			request.Host = tc.host

			if tc.forwarded != "" {
				request.Header.Set("X-Forwarded-For", tc.forwarded)
			}

			recorder := httptest.NewRecorder()
			private(tc.publicURL, metrics).ServeHTTP(recorder, request)

			if recorder.Code != tc.wantStatus {
				t.Errorf("status = %d, want %d", recorder.Code, tc.wantStatus)
			}
		})
	}
}

// The tests of this package run their gateway with a shorter interval. This
// is what says that a replica outside of them looks as often as
// snapshot.Interval says.
func TestRefreshInterval(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		options []Option
		want    time.Duration
	}{
		{name: "a replica as it runs", want: snapshot.Interval},
		{name: "with other options", options: []Option{WithBuild(Build{Version: "1.0.0"})}, want: snapshot.Interval},
		{name: "a gateway in a test", options: []Option{WithRefreshInterval(50 * time.Millisecond)}, want: 50 * time.Millisecond},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := New(tc.options...).refresh; got != tc.want {
				t.Errorf("a replica looks every %s, want %s", got, tc.want)
			}
		})
	}
}
