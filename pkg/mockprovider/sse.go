package mockprovider

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

// events sends the events of one stream.
type events struct {
	exchange *exchange

	// fail sends the error event of the format.
	fail func()

	started  bool
	sent     int
	finished bool
}

// send writes one event. Without a name, it has only data.
func (events *events) send(name string, data any) {
	encoded, _ := json.Marshal(data)
	events.raw(name, string(encoded))
}

func (events *events) raw(name, data string) {
	writer := events.exchange.writer

	if !events.started {
		events.started = true
		writer.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		writer.WriteHeader(http.StatusOK)
	}

	if name != "" {
		_, _ = fmt.Fprintf(writer, "event: %s\n", name)
	}

	_, _ = fmt.Fprintf(writer, "data: %s\n\n", data)
	_ = http.NewResponseController(writer).Flush()
}

// next waits before a piece. It returns false when the stream is over,
// because the client left or the mock was told to fail.
func (events *events) next() bool {
	if events.sent >= events.exchange.behavior.AfterChunks && !events.healthy() {
		return false
	}

	select {
	case <-events.exchange.request.Context().Done():
		return false
	case <-time.After(events.exchange.behavior.pause()):
	}

	events.sent++

	return true
}

// end has to be called before the last events. A short answer fails here.
func (events *events) end() bool {
	events.finished = events.healthy()

	return events.finished
}

// healthy carries out a planned failure.
func (events *events) healthy() bool {
	switch events.exchange.behavior.Fault {
	case FaultBreak:
		panic(http.ErrAbortHandler) // This is how net/http closes a connection early.
	case FaultError:
		events.fail()

		return false
	case FaultHang, "":
	}

	return true
}
