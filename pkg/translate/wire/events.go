package wire

import "bytes"

// maxEvent bounds the memory for one event. The largest real ones repeat a
// whole answer, which is a few megabytes.
const maxEvent = 16 << 20

// Events collects the data of server-sent events. Unlike sse.Tap it never
// skips anything: the converter would silently lose a part of the answer.
type Events struct {
	handle func(data []byte)
	line   []byte
	data   []byte
	filled bool
	broken bool
}

// NewEvents returns a reader that calls handle with the data of each event.
// The data is only valid during the call.
func NewEvents(handle func(data []byte)) *Events {
	return &Events{handle: handle}
}

// Feed takes the next bytes. It returns false once an event was too large;
// the reader can't be used after that.
func (events *Events) Feed(chunk []byte) bool {
	for len(chunk) > 0 && !events.broken {
		end := bytes.IndexByte(chunk, '\n')
		if end < 0 {
			events.line = append(events.line, chunk...)
			events.check()

			break
		}

		line := chunk[:end]
		if len(events.line) > 0 {
			events.line = append(events.line, line...)
			line = events.line
		}

		events.finish(bytes.TrimSuffix(line, []byte{'\r'}))
		events.line = events.line[:0]
		events.check()

		chunk = chunk[end+1:]
	}

	return !events.broken
}

// Flush handles an event whose closing empty line is missing.
func (events *Events) Flush() {
	if events.broken {
		return
	}

	if len(events.line) > 0 {
		events.finish(bytes.TrimSuffix(events.line, []byte{'\r'}))
		events.line = nil
	}

	events.finish(nil)
}

func (events *Events) check() {
	if len(events.line)+len(events.data) > maxEvent {
		events.broken = true
		events.line, events.data = nil, nil
	}
}

// finish handles a line without its end.
func (events *Events) finish(line []byte) {
	if len(line) == 0 {
		if events.filled {
			events.handle(events.data)
		}

		events.data, events.filled = events.data[:0], false

		return
	}

	value, isData := bytes.CutPrefix(line, []byte("data:"))
	if !isData {
		return
	}

	if events.filled {
		events.data = append(events.data, '\n')
	}

	events.data = append(events.data, bytes.TrimPrefix(value, []byte{' '})...)
	events.filled = true
}

// Event appends a server-sent event. Without a name only the data is sent.
func Event(buffer []byte, name string, data []byte) []byte {
	if name != "" {
		buffer = append(buffer, "event: "...)
		buffer = append(buffer, name...)
		buffer = append(buffer, '\n')
	}

	buffer = append(buffer, "data: "...)
	buffer = append(buffer, data...)

	return append(buffer, '\n', '\n')
}
