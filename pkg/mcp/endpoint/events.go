package endpoint

import (
	"bufio"
	"bytes"
	"io"
	"sync"

	"github.com/spechtlabs/ai-gateway/pkg/mcp/rpc"
)

// event is one event of a server's stream.
type event struct {
	// raw is the event as it came, with the empty line that ends it.
	raw []byte

	// message is what the event carries, if it carries one.
	message   rpc.Message
	isMessage bool
}

// source is a server's answer that the gateway reads message by message,
// because one of them may be a question for a person.
type source struct {
	body   io.Closer
	events chan event
	stop   chan struct{}
	once   sync.Once

	// single is an answer that is one message and no stream.
	single *outcome
}

// follow reads the stream of an answer into events until it ends or the
// source is closed.
func follow(body io.ReadCloser) *source {
	src := &source{body: body, events: make(chan event), stop: make(chan struct{})}

	// It ends with the stream, which close ends.
	go readEvents(body, src.events, src.stop)

	return src
}

// close ends the call at the server.
func (src *source) close() {
	src.once.Do(func() {
		close(src.stop)

		_ = src.body.Close()
	})
}

// readEvents splits a stream into its events. An event larger than an
// answer may be ends the stream.
func readEvents(body io.Reader, events chan<- event, stop <-chan struct{}) {
	defer close(events)

	reader := bufio.NewReaderSize(body, chunkSize)

	var raw, data []byte

	for {
		line, readErr := reader.ReadBytes('\n')
		raw = append(raw, line...)
		content := bytes.TrimRight(line, "\r\n")
		data = withData(data, content)

		if len(content) == 0 || readErr != nil {
			if !pass(event{raw: raw}, data, events, stop) {
				return
			}

			raw, data = nil, nil
		}

		if readErr != nil || len(raw) > maxAnswer {
			return
		}
	}
}

// withData adds what a line of an event holds of its data.
func withData(data, line []byte) []byte {
	value, isData := bytes.CutPrefix(line, []byte("data:"))
	if !isData {
		return data
	}

	if len(data) > 0 {
		data = append(data, '\n')
	}

	return append(data, bytes.TrimPrefix(value, []byte(" "))...)
}

// pass hands an event on, unless it is only empty lines. It reports false
// if nobody reads anymore.
func pass(next event, data []byte, events chan<- event, stop <-chan struct{}) bool {
	if len(bytes.TrimSpace(next.raw)) == 0 {
		return true
	}

	next.message, next.isMessage = rpc.Parse(bytes.TrimSpace(data))

	select {
	case events <- next:
		return true
	case <-stop:
		return false
	}
}
