package anthropic_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/spechtlabs/ai-gateway/pkg/credential/static"
	"github.com/spechtlabs/ai-gateway/pkg/provider"
	"github.com/spechtlabs/ai-gateway/pkg/provider/anthropic"
)

func newClient(t *testing.T, handler http.HandlerFunc, options ...anthropic.Option) *anthropic.Client {
	t.Helper()

	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	key := static.New("env://KEY", func(string) (string, bool) { return "upstream-key", true })

	return anthropic.New(key, append(options, anthropic.WithBaseURL(server.URL))...)
}

func TestCallHeaders(t *testing.T) {
	t.Parallel()

	var got http.Header

	client := newClient(t, func(writer http.ResponseWriter, request *http.Request) {
		got = request.Header.Clone()

		writer.Header().Set("Request-Id", "req_1")
		writer.Header().Set("Anthropic-Ratelimit-Tokens-Remaining", "5")
		writer.Header().Set("Anthropic-Organization-Id", "org")
	})

	response, callErr := client.Call(t.Context(), provider.Call{Header: http.Header{
		"Authorization": {"Bearer users-token"}, "X-Api-Key": {"users-token"}, "Cookie": {"users-cookie"},
		"X-Claude-Code-Session-Id": {"session"}, "Anthropic-Beta": {"one,two", "three"}, "Anthropic-Version": {"2024-01-01"},
	}})
	if callErr != nil {
		t.Fatal(callErr.Display())
	}
	defer func() { _ = response.Body.Close() }()

	for _, name := range []string{"Authorization", "Cookie", "X-Claude-Code-Session-Id"} {
		if got.Get(name) != "" {
			t.Errorf("the client's %s reached the provider", name)
		}
	}

	if got.Get("X-Api-Key") != "upstream-key" || got.Get("Anthropic-Version") != "2024-01-01" || len(got.Values("Anthropic-Beta")) != 2 {
		t.Errorf("provider got %v", got)
	}

	if response.Header.Get("Request-Id") != "req_1" || len(response.Header) != 1 {
		t.Errorf("client gets %v, want only the request ID", response.Header)
	}
}

// A redirect would carry the prompt and the key to another address.
func TestCallIgnoresRedirects(t *testing.T) {
	t.Parallel()

	calls := 0
	client := newClient(t, func(writer http.ResponseWriter, request *http.Request) {
		calls++
		http.Redirect(writer, request, "/elsewhere", http.StatusTemporaryRedirect)
	})

	response, callErr := client.Call(t.Context(), provider.Call{})
	if callErr != nil {
		t.Fatal(callErr.Display())
	}
	defer func() { _ = response.Body.Close() }()

	if calls != 1 || response.Status != http.StatusTemporaryRedirect {
		t.Errorf("%d calls, status %d", calls, response.Status)
	}
}

func TestTimeouts(t *testing.T) {
	t.Parallel()

	hang := func(request *http.Request) {
		select {
		case <-request.Context().Done():
		case <-time.After(5 * time.Second):
		}
	}

	t.Run("no first byte", func(t *testing.T) {
		t.Parallel()

		client := newClient(t, func(_ http.ResponseWriter, request *http.Request) { hang(request) }, anthropic.WithFirstByteTimeout(50*time.Millisecond))

		if _, callErr := client.Call(t.Context(), provider.Call{}); callErr == nil { //nolint:bodyclose // There is none.
			t.Error("the call succeeded")
		}
	})

	t.Run("silence in the stream", func(t *testing.T) {
		t.Parallel()

		client := newClient(t, func(writer http.ResponseWriter, request *http.Request) {
			_, _ = io.WriteString(writer, "start")
			_ = http.NewResponseController(writer).Flush()
			hang(request)
		}, anthropic.WithIdleTimeout(50*time.Millisecond))

		response, callErr := client.Call(t.Context(), provider.Call{})
		if callErr != nil {
			t.Fatal(callErr.Display())
		}
		defer func() { _ = response.Body.Close() }()

		if body, readErr := io.ReadAll(response.Body); readErr == nil || string(body) != "start" {
			t.Errorf("body = %q, error = %v", body, readErr)
		}
	})
}
