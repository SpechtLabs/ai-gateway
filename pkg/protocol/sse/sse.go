// Package sse reads the data of server-sent events out of a byte stream that
// passes through unchanged.
package sse

import "bytes"

// maxLine bounds the memory for one line. A longer one is skipped, which
// only means that the gateway doesn't look at it.
const maxLine = 4 << 20

// prefix starts every line that carries data.
var prefix = []byte("data:")

// Tap receives the bytes of a stream and calls a function with the data of
// every event. It keeps only the unfinished line.
type Tap struct {
	handle   func(data []byte)
	pending  []byte
	skipping bool
}

// NewTap returns a tap that calls handle. The data is only valid during the
// call.
func NewTap(handle func(data []byte)) *Tap {
	return &Tap{handle: handle}
}

// Feed takes the next bytes of the stream.
func (tap *Tap) Feed(chunk []byte) {
	for len(chunk) > 0 {
		end := bytes.IndexByte(chunk, '\n')
		if end < 0 {
			tap.keep(chunk)

			return
		}

		tap.finish(chunk[:end])
		chunk = chunk[end+1:]
	}
}

// keep stores the start of a line for the next chunk.
func (tap *Tap) keep(part []byte) {
	if tap.skipping {
		return
	}

	if len(tap.pending)+len(part) > maxLine {
		tap.skipping = true
		tap.pending = nil

		return
	}

	tap.pending = append(tap.pending, part...)
}

// finish handles the end of a line.
func (tap *Tap) finish(rest []byte) {
	if tap.skipping {
		tap.skipping = false

		return
	}

	line := rest
	if len(tap.pending) > 0 {
		tap.pending = append(tap.pending, rest...)
		line = tap.pending
		tap.pending = tap.pending[:0]
	}

	if data, isData := bytes.CutPrefix(line, prefix); isData {
		tap.handle(bytes.TrimSpace(data))
	}
}
