// Package wire writes JSON and reads server-sent events for the converters.
//
//	writer.go   JSON in a fixed field order, without reflection
//	events.go   the data of server-sent events, in full or as an error
//	partial.go  a string value out of JSON that is still arriving
package wire

import (
	"strconv"
	"unicode/utf8"
)

// Writer builds one JSON value. It sets the commas itself. The same calls
// always give the same bytes, which keeps the provider's prompt cache.
type Writer struct {
	buffer []byte
}

// NewWriter returns a writer with room for size bytes.
func NewWriter(size int) *Writer {
	return &Writer{buffer: make([]byte, 0, size)}
}

// Bytes returns what was written. It is valid until the next write.
func (writer *Writer) Bytes() []byte {
	return writer.buffer
}

// Object starts an object.
func (writer *Writer) Object() {
	writer.separate()
	writer.buffer = append(writer.buffer, '{')
}

// EndObject ends an object.
func (writer *Writer) EndObject() {
	writer.buffer = append(writer.buffer, '}')
}

// Array starts an array.
func (writer *Writer) Array() {
	writer.separate()
	writer.buffer = append(writer.buffer, '[')
}

// EndArray ends an array.
func (writer *Writer) EndArray() {
	writer.buffer = append(writer.buffer, ']')
}

// Key starts a field.
func (writer *Writer) Key(name string) {
	writer.String(name)
	writer.buffer = append(writer.buffer, ':')
}

// String writes a string.
func (writer *Writer) String(value string) {
	writer.separate()
	writer.buffer = append(writer.buffer, '"')
	writer.buffer = appendEscaped(writer.buffer, value)
	writer.buffer = append(writer.buffer, '"')
}

// Raw writes a value that already is JSON.
func (writer *Writer) Raw(value string) {
	writer.separate()
	writer.buffer = append(writer.buffer, value...)
}

// Int writes a number.
func (writer *Writer) Int(value int64) {
	writer.separate()
	writer.buffer = strconv.AppendInt(writer.buffer, value, 10)
}

// Bool writes true or false.
func (writer *Writer) Bool(value bool) {
	writer.separate()
	writer.buffer = strconv.AppendBool(writer.buffer, value)
}

// Text writes a field with a string.
func (writer *Writer) Text(name, value string) {
	writer.Key(name)
	writer.String(value)
}

// RawField writes a field whose value already is JSON.
func (writer *Writer) RawField(name, value string) {
	writer.Key(name)
	writer.Raw(value)
}

// Number writes a field with a number.
func (writer *Writer) Number(name string, value int64) {
	writer.Key(name)
	writer.Int(value)
}

// Flag writes a field with true or false.
func (writer *Writer) Flag(name string, value bool) {
	writer.Key(name)
	writer.Bool(value)
}

// separate writes a comma if a value came before.
func (writer *Writer) separate() {
	if len(writer.buffer) == 0 {
		return
	}

	switch writer.buffer[len(writer.buffer)-1] {
	case '{', '[', ':':
	default:
		writer.buffer = append(writer.buffer, ',')
	}
}

// Quote returns a string as JSON.
func Quote(value string) string {
	writer := NewWriter(len(value) + 2)
	writer.String(value)

	return string(writer.buffer)
}

// DataURL returns a file as a data URL.
func DataURL(mediaType, data string) string {
	return "data:" + mediaType + ";base64," + data
}

const hex = "0123456789abcdef"

// appendEscaped copies runs of harmless bytes at once, because most of a
// conversation is plain text.
func appendEscaped(buffer []byte, value string) []byte {
	start := 0

	for index := 0; index < len(value); {
		char := value[index]
		if char >= ' ' && char != '"' && char != '\\' && char < utf8.RuneSelf {
			index++

			continue
		}

		if char >= utf8.RuneSelf {
			decoded, size := utf8.DecodeRuneInString(value[index:])
			if decoded != utf8.RuneError || size > 1 {
				index += size

				continue
			}

			buffer = append(buffer, value[start:index]...)
			buffer = append(buffer, `�`...)
		} else {
			buffer = append(buffer, value[start:index]...)
			buffer = appendEscape(buffer, char)
		}

		index++
		start = index
	}

	return append(buffer, value[start:]...)
}

func appendEscape(buffer []byte, char byte) []byte {
	switch char {
	case '"', '\\':
		return append(buffer, '\\', char)
	case '\n':
		return append(buffer, '\\', 'n')
	case '\r':
		return append(buffer, '\\', 'r')
	case '\t':
		return append(buffer, '\\', 't')
	default:
		return append(buffer, '\\', 'u', '0', '0', hex[char>>4], hex[char&0xf])
	}
}
