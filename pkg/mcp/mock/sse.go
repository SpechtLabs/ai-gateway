package mock

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"

	"github.com/spechtlabs/ai-gateway/pkg/mcp/rpc"
)

// SSE is a fake server of the older transport, "HTTP with SSE" of
// revision 2024-11-05: a GET opens a stream that names where to post, and
// every answer comes on the stream. It offers the tools of the other
// fakes. It is safe for concurrent use.
type SSE struct {
	tools *Server

	mutex   sync.Mutex
	streams map[string]chan []byte
	opened  int
	posted  []Received
}

// NewSSE returns a server of the older transport.
func NewSSE(options ...Option) *SSE {
	return &SSE{tools: build(false, options), streams: map[string]chan []byte{}}
}

// Drop closes every open stream and forgets it, as a restart does.
func (server *SSE) Drop() {
	server.mutex.Lock()
	defer server.mutex.Unlock()

	for id, events := range server.streams {
		close(events)
		delete(server.streams, id)
	}
}

// Opened is how many streams were opened so far, and Open how many are
// open now.
func (server *SSE) Opened() (opened, open int) {
	server.mutex.Lock()
	defer server.mutex.Unlock()

	return server.opened, len(server.streams)
}

// Received returns the messages that were posted so far.
func (server *SSE) Received() []Received {
	server.mutex.Lock()
	defer server.mutex.Unlock()

	return append([]Received(nil), server.posted...)
}

// ServeHTTP implements http.Handler.
func (server *SSE) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	switch request.Method {
	case http.MethodGet:
		server.open(writer, request)
	case http.MethodPost:
		server.post(writer, request)
	default:
		writer.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func (server *SSE) open(writer http.ResponseWriter, request *http.Request) {
	id, events := newID(), make(chan []byte, 16)

	server.mutex.Lock()
	server.streams[id] = events
	server.opened++
	server.mutex.Unlock()

	defer func() {
		server.mutex.Lock()
		delete(server.streams, id)
		server.mutex.Unlock()
	}()

	writer.Header().Set("Content-Type", "text/event-stream")
	writer.WriteHeader(http.StatusOK)

	out := http.NewResponseController(writer)

	// A relative address, as most servers of this transport send it.
	_, _ = writer.Write([]byte("event: endpoint\ndata: " + request.URL.Path + "?sessionId=" + id + "\n\n")) //nolint:gosec // G705: an event stream of a fake for tests, which no browser renders.
	_ = out.Flush()

	for {
		select {
		case <-request.Context().Done():
			return
		case message, open := <-events:
			if !open {
				return
			}

			_, _ = writer.Write(append(append([]byte("event: message\ndata: "), message...), "\n\n"...))
			_ = out.Flush()
		}
	}
}

func (server *SSE) post(writer http.ResponseWriter, request *http.Request) {
	body, _ := io.ReadAll(io.LimitReader(request.Body, 1<<20))
	message, isMessage := rpc.Parse(body)
	id := request.URL.Query().Get("sessionId")

	server.mutex.Lock()
	_, known := server.streams[id]

	if isMessage && known {
		server.posted = append(server.posted, Received{Method: message.Method, Name: rpc.Name(message), Session: id, Header: request.Header.Clone(), Body: body})
	}
	server.mutex.Unlock()

	switch {
	case !isMessage:
		writer.WriteHeader(http.StatusBadRequest)

		return
	case !known:
		writer.WriteHeader(http.StatusNotFound)

		return
	}

	writer.WriteHeader(http.StatusAccepted)

	if !message.IsRequest() {
		return
	}

	// The answer goes to the stream, when it is there. The request that
	// posted the message doesn't wait for it.
	asked := request.Clone(context.WithoutCancel(request.Context()))

	go func() {
		for _, answer := range server.answers(asked, message) {
			server.send(id, answer)
		}
	}()
}

func (server *SSE) send(id string, message []byte) {
	server.mutex.Lock()
	defer server.mutex.Unlock()

	if events, open := server.streams[id]; open {
		select {
		case events <- message:
		default:
		}
	}
}

// answers lets the fake of the newer transport answer, and takes its
// messages out of what it wrote.
func (server *SSE) answers(request *http.Request, message rpc.Message) [][]byte {
	if message.Method == rpc.MethodInitialize {
		return [][]byte{rpc.Result(message.ID, []byte(`{"protocolVersion":"2024-11-05","capabilities":{"tools":{}},"serverInfo":{"name":"mock-sse","version":"1.0.0"},"instructions":"A server of the older transport."}`))}
	}

	recorder := httptest.NewRecorder()
	server.tools.answer(recorder, request, message)

	if !strings.HasPrefix(recorder.Header().Get("Content-Type"), "text/event-stream") {
		return [][]byte{bytes.TrimSpace(recorder.Body.Bytes())}
	}

	var messages [][]byte

	for line := range strings.Lines(recorder.Body.String()) {
		if data, isData := strings.CutPrefix(strings.TrimSpace(line), "data: "); isData {
			messages = append(messages, []byte(data))
		}
	}

	return messages
}
