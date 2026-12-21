package content

import (
	"encoding/json"
	"errors"
	"io"
	"strings"
	"unicode/utf8"
)

// Shorten returns a JSON document with at most limit bytes in its texts, and
// everything else as it was: the fields in their order, the numbers as they
// were written. A text that doesn't fit ends with the cut mark, and one
// after the limit is only the mark, so the document can still be read as
// JSON. Nothing is redacted. It reports false for a text that is not one
// JSON document.
func Shorten(text string, limit int) (string, bool) {
	decoder := json.NewDecoder(strings.NewReader(text))
	decoder.UseNumber()

	shortener := &shortener{left: limit}

	for {
		token, tokenErr := decoder.Token()
		if errors.Is(tokenErr, io.EOF) {
			break
		}

		if tokenErr != nil {
			return "", false
		}

		shortener.token(token)
	}

	if len(shortener.open) != 0 || shortener.documents != 1 {
		return "", false
	}

	return shortener.result.String(), true
}

// shortener writes the tokens of a document again.
type shortener struct {
	result strings.Builder
	left   int

	// open holds the objects and lists the writer is in, and documents
	// counts the values outside of all of them.
	open      []level
	documents int
}

// level is one object or list.
type level struct {
	object bool
	// written counts the names and values so far.
	written int
}

func (shortener *shortener) token(token json.Token) {
	switch typed := token.(type) {
	case json.Delim:
		shortener.delimiter(typed)
	case string:
		if shortener.before() {
			shortener.result.WriteString(encode(typed))
			shortener.result.WriteByte(':')

			return
		}

		shortener.result.WriteString(encode(shortener.shorten(typed)))
	case json.Number:
		shortener.before()
		shortener.result.WriteString(typed.String())
	default:
		shortener.before()
		shortener.result.WriteString(encode(typed))
	}
}

func (shortener *shortener) delimiter(delimiter json.Delim) {
	if delimiter == '}' || delimiter == ']' {
		shortener.open = shortener.open[:len(shortener.open)-1]
		shortener.result.WriteRune(rune(delimiter))

		return
	}

	shortener.before()
	shortener.result.WriteRune(rune(delimiter))
	shortener.open = append(shortener.open, level{object: delimiter == '{'})
}

// before writes the comma a name or value needs, and reports whether what
// follows is the name of a field.
func (shortener *shortener) before() bool {
	if len(shortener.open) == 0 {
		shortener.documents++

		return false
	}

	current := &shortener.open[len(shortener.open)-1]
	isName := current.object && current.written%2 == 0

	if current.written > 0 && (!current.object || isName) {
		shortener.result.WriteByte(',')
	}

	current.written++

	return isName
}

// shorten returns as much of a text as may still be kept.
func (shortener *shortener) shorten(text string) string {
	switch {
	case text == "":
		return text
	case shortener.left <= 0:
		return cutMark
	case len(text) > shortener.left:
		end := shortener.left
		for end > 0 && !utf8.RuneStart(text[end]) {
			end--
		}

		shortener.left = 0

		return text[:end] + cutMark
	}

	shortener.left -= len(text)

	return text
}
