package transport_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/credential"
	"github.com/spechtlabs/ai-gateway/pkg/credential/refresh"
	"github.com/spechtlabs/ai-gateway/pkg/provider/transport"
)

func tokens(calls *atomic.Int64) credential.Login {
	return credential.NewBearer(refresh.New(func(context.Context, refresh.Key) (refresh.Token, humane.Error) {
		return refresh.Token{Value: fmt.Sprintf("token-%d", calls.Add(1)), Expires: time.Now().Add(time.Hour)}, nil
	}).Source(refresh.Key{}))
}

// Every request is rejected with the first token. All of them have to succeed
// after one common refresh.
func TestRejectedLogins(t *testing.T) {
	t.Parallel()

	var refreshes atomic.Int64

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Header.Get("Authorization") == "Bearer token-1" {
			writer.WriteHeader(http.StatusUnauthorized)
		}

		_, _ = io.Copy(writer, request.Body)
	}))
	t.Cleanup(server.Close)

	client, login := transport.New(transport.Settings{}), tokens(&refreshes)

	var callers sync.WaitGroup
	for range 50 {
		callers.Go(func() {
			response, sendErr := client.Send(t.Context(), transport.Request{URL: server.URL, Body: []byte("prompt"), Login: login})
			if sendErr != nil {
				t.Error(sendErr.Display())

				return
			}
			defer func() { _ = response.Body.Close() }()

			if body, readErr := io.ReadAll(response.Body); readErr != nil || string(body) != "prompt" || response.Status != http.StatusOK {
				t.Errorf("status %d, body %q, error %v", response.Status, body, readErr)
			}
		})
	}

	callers.Wait()

	if refreshes.Load() != 2 {
		t.Errorf("%d logins, want 2", refreshes.Load())
	}
}

// A login that stays rejected is passed on after the second attempt.
func TestRejectedTwice(t *testing.T) {
	t.Parallel()

	var calls, refreshes atomic.Int64

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		writer.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(writer, "refused")
	}))
	t.Cleanup(server.Close)

	response, sendErr := transport.New(transport.Settings{}).Send(t.Context(), transport.Request{URL: server.URL, Login: tokens(&refreshes)})
	if sendErr != nil {
		t.Fatal(sendErr.Display())
	}
	defer func() { _ = response.Body.Close() }()

	if body, _ := io.ReadAll(response.Body); response.Status != http.StatusUnauthorized || string(body) != "refused" || calls.Load() != 2 {
		t.Errorf("status %d with %q after %d calls", response.Status, body, calls.Load())
	}
}
