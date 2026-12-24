package upstream_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/spechtlabs/ai-gateway/pkg/mcp/dial"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/rpc"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/upstream"
)

// hard is a server of the older transport that misbehaves on request: the
// tool `die` is taken and never answered, because the stream closes, and
// the tool `flood` starts an event that never ends.
type hard struct {
	mutex   sync.Mutex
	streams []chan string
	calls   map[string]int
}

func (server *hard) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	if request.Method == http.MethodGet {
		server.stream(writer, request)

		return
	}

	body := make([]byte, 1<<16)
	read, _ := request.Body.Read(body)
	message, _ := rpc.Parse(body[:read])

	server.mutex.Lock()
	out := server.streams[len(server.streams)-1]
	server.calls[rpc.Name(message)+message.Method]++
	server.mutex.Unlock()

	writer.WriteHeader(http.StatusAccepted)

	switch {
	case message.Method == rpc.MethodInitialize:
		out <- "data: " + string(rpc.Result(message.ID, []byte(`{"protocolVersion":"2024-11-05","capabilities":{"tools":{}},"serverInfo":{"name":"hard","version":"1"}}`))) + "\n\n"
	case rpc.Name(message) == "die":
		close(out)
	case rpc.Name(message) == "flood":
		out <- "flood"
	case message.IsRequest():
		out <- "data: " + string(rpc.Result(message.ID, []byte(`{"content":[{"type":"text","text":"fine"}]}`))) + "\n\n"
	}
}

func (server *hard) stream(writer http.ResponseWriter, request *http.Request) {
	out := make(chan string, 8)

	server.mutex.Lock()
	server.streams = append(server.streams, out)
	server.mutex.Unlock()

	writer.Header().Set("Content-Type", "text/event-stream")
	_, _ = writer.Write([]byte("event: endpoint\ndata: /post\n\n"))
	writer.(http.Flusher).Flush()

	for {
		select {
		case <-request.Context().Done():
			return
		case event, open := <-out:
			if !open {
				return
			}

			if event == "flood" {
				server.flood(writer, request)

				return
			}

			_, _ = writer.Write([]byte(event))
			writer.(http.Flusher).Flush()
		}
	}
}

// flood writes one event of 24 MiB that never ends, and then waits.
func (server *hard) flood(writer http.ResponseWriter, request *http.Request) {
	line := []byte("data: " + strings.Repeat("x", 1<<20) + "\n")

	for range 24 {
		if _, writeErr := writer.Write(line); writeErr != nil {
			return
		}
	}

	writer.(http.Flusher).Flush()

	<-request.Context().Done()
}

func (server *hard) count(what string) int {
	server.mutex.Lock()
	defer server.mutex.Unlock()

	return server.calls[what]
}

func newHard(t *testing.T) (*upstream.Client, *hard) {
	t.Helper()

	fake := &hard{calls: map[string]int{}}
	server := httptest.NewServer(fake)

	t.Cleanup(server.CloseClientConnections)

	return upstream.New("hard", server.URL+"/sse", dial.NewClient(dial.WithPrivate(true)), upstream.WithSSE()), fake
}

// A call the server took is not sent again when its stream ends before
// the answer: the tool may have done what it does.
func TestACallTheServerTookIsNotSentTwice(t *testing.T) {
	t.Parallel()

	client, fake := newHard(t)

	answered(t, client, call("eva", 1, "echo", `{}`))

	_, sendErr := client.Send(t.Context(), call("eva", 2, "die", `{}`))
	if sendErr == nil || !strings.Contains(sendErr.Error(), "closed its stream before it answered") {
		t.Fatalf("Send() = %v, want the stream's end", sendErr)
	}

	if sent := fake.count("die" + rpc.MethodToolsCall); sent != 1 {
		t.Errorf("the server got the call %d times, want once", sent)
	}

	// The next call gets a new stream.
	answered(t, client, call("eva", 3, "echo", `{}`))

	if opened := fake.count(rpc.MethodInitialize); opened != 2 {
		t.Errorf("%d streams were opened, want two", opened)
	}
}

// An event is bounded, however many lines it has.
func TestAnEventWithoutEnd(t *testing.T) {
	t.Parallel()

	client, _ := newHard(t)

	answered(t, client, call("eva", 1, "echo", `{}`))

	bounded, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()

	_, sendErr := client.Send(bounded, call("eva", 2, "flood", `{}`))
	if sendErr == nil || bounded.Err() != nil || !strings.Contains(sendErr.Error(), "closed its stream") {
		t.Fatalf("Send() = %v, want the stream's end before the wait is over", sendErr)
	}
}

// A server that takes the connection and never answers holds a request
// no longer than the request lasts.
func TestAServerThatNeverAnswersTheStream(t *testing.T) {
	t.Parallel()

	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, request *http.Request) {
		select {
		case <-release:
		case <-request.Context().Done():
		}
	}))

	t.Cleanup(func() {
		close(release)
		server.Close()
	})

	client := upstream.New("silent", server.URL+"/sse", dial.NewClient(dial.WithPrivate(true)), upstream.WithSSE())

	bounded, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()

	done := make(chan struct{})

	go func() {
		defer close(done)

		if _, sendErr := client.Send(bounded, call("eva", 1, "echo", `{}`)); sendErr == nil {
			t.Error("Send() to a silent server gave an answer")
		}
	}()

	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("Send() still waits for a server that says nothing")
	}
}
