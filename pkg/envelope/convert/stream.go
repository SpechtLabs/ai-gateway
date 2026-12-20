package convert

import (
	"bytes"
	"slices"
)

// maxLine bounds the memory for one line of a stream. The last event of a
// Responses stream repeats the whole answer, so lines can be long.
const maxLine = 64 << 20

// dataField starts the lines of a stream that carry data.
var dataField = []byte("data:")

// stream is the unfinished line of a stream.
type stream struct {
	pending []byte

	// passing is set while a line that got too long goes through as it is.
	passing bool
}

// Feed takes the next bytes of a stream, cut anywhere, and returns what the
// client gets for them. Lines, line ends and comments stay as they are. Only
// complete lines come out, which costs no time: a provider sends events as a
// whole.
//
// Every event has to have its data in one line. All providers do that.
func (answer *Answer) Feed(chunk []byte) []byte {
	// Nearly every line comes out as it went in, so the answer is about as
	// long as the chunk.
	result := make([]byte, 0, len(chunk))

	for len(chunk) > 0 {
		end := bytes.IndexByte(chunk, '\n')
		if end < 0 {
			return append(result, answer.keep(chunk)...)
		}

		result = append(result, answer.finish(chunk[:end])...)
		result = append(result, '\n')
		chunk = chunk[end+1:]
	}

	return result
}

// Close returns what is left when the stream ends in the middle of a line.
func (answer *Answer) Close() []byte {
	return answer.finish(nil)
}

// keep stores the start of a line. It returns the line if it got too long.
func (answer *Answer) keep(part []byte) []byte {
	if answer.stream.passing {
		return part
	}

	answer.stream.pending = append(answer.stream.pending, part...)

	if len(answer.stream.pending) <= maxLine {
		return nil
	}

	long := answer.stream.pending
	answer.stream = stream{passing: true}

	return long
}

// finish handles the end of a line.
func (answer *Answer) finish(rest []byte) []byte {
	if answer.stream.passing {
		answer.stream.passing = false

		return rest
	}

	line := rest
	if len(answer.stream.pending) > 0 {
		line = slices.Concat(answer.stream.pending, rest)
		answer.stream.pending = nil
	}

	data, isData := bytes.CutPrefix(line, dataField)
	if !isData {
		return line
	}

	// The space after the colon and a carriage return are no part of the
	// document.
	document := bytes.TrimSpace(data)

	sealed := answer.document(document)
	if bytes.Equal(sealed, document) {
		return line
	}

	start := len(line) - len(bytes.TrimLeft(data, " \t\r"))
	result := append([]byte{}, line[:start]...)
	result = append(result, sealed...)

	return append(result, line[start+len(document):]...)
}
