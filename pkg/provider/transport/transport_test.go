package transport_test

import (
	"context"
	"fmt"
	"io"
	"net"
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

// Elsewhere, every request opened a new connection to the provider, which
// with TLS is a handshake each. Here requests that follow each other share
// one, and requests at the same time open only as many as run at once.
func TestConnectionsAreReused(t *testing.T) {
	t.Parallel()

	var opened, refreshes atomic.Int64

	server := httptest.NewUnstartedServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		_, _ = io.Copy(writer, request.Body)
	}))
	server.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			opened.Add(1)
		}
	}
	server.Start()
	t.Cleanup(server.Close)

	client, login := transport.New(transport.Settings{}), tokens(&refreshes)

	send := func() {
		response, sendErr := client.Send(t.Context(), transport.Request{URL: server.URL, Body: []byte("prompt"), Login: login})
		if sendErr != nil {
			t.Error(sendErr.Display())

			return
		}

		// A connection goes back for the next request once its answer
		// was read to the end.
		_, _ = io.Copy(io.Discard, response.Body)
		_ = response.Body.Close()
	}

	for range 20 {
		send()
	}

	if opened.Load() != 1 {
		t.Errorf("20 requests in a row opened %d connections, want 1", opened.Load())
	}

	// Eight at once need at most eight, and the waves after the first find
	// them open.
	const atOnce = 8

	for range 10 {
		var callers sync.WaitGroup
		for range atOnce {
			callers.Go(send)
		}

		callers.Wait()
	}

	if opened.Load() > atOnce {
		t.Errorf("ten waves of %d requests opened %d connections, want no more than run at once", atOnce, opened.Load())
	}
}
