package connect_test

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/credential/google"
	"github.com/spechtlabs/ai-gateway/pkg/credential/resolver"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/provider"
	"github.com/spechtlabs/ai-gateway/pkg/provider/connect"
)

// TestFirstByteTimeout checks which wait for the first byte applies: the
// upstream's own, and `failover.timeout` where the upstream sets none.
func TestFirstByteTimeout(t *testing.T) {
	t.Parallel()

	const answersAfter = 300 * time.Millisecond

	slow := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		select {
		case <-time.After(answersAfter):
		case <-request.Context().Done():
		}

		writer.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(slow.Close)

	cases := []struct {
		name     string
		failover time.Duration
		upstream time.Duration
		wantErr  bool
	}{
		{name: "neither is set", wantErr: false},
		{name: "the failover's applies", failover: 20 * time.Millisecond, wantErr: true},
		{name: "the upstream's is longer and wins", failover: 20 * time.Millisecond, upstream: 5 * time.Second, wantErr: false},
		{name: "the upstream's is shorter and wins", failover: 5 * time.Second, upstream: 20 * time.Millisecond, wantErr: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			account := google.New()
			connector := connect.New(resolver.New(func(string) (string, bool) { return "", false }, account), account, false, connect.WithFirstByteTimeout(tc.failover))

			client, _, connectErr := connector.Provider(config.Upstream{Type: config.UpstreamMock, BaseURL: slow.URL, FirstByteTimeout: tc.upstream})
			if connectErr != nil {
				t.Fatal(connectErr.Display())
			}

			response, callErr := client.Call(t.Context(), provider.Call{Format: protocol.FormatMessages, Body: []byte(`{}`)})
			if response != nil {
				_ = response.Body.Close()
			}

			if (callErr != nil) != tc.wantErr {
				t.Errorf("Call() failed: %v, want a failure: %t", callErr, tc.wantErr)
			}
		})
	}
}
