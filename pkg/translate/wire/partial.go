package wire

import (
	"strings"

	"github.com/spechtlabs/ai-gateway/pkg/protocol/scan"

	"github.com/tidwall/gjson"
)

// Partial reads the string value of the first field of a JSON object while
// the object is still arriving. It passes on every piece that is complete.
type Partial struct {
	field   string
	raw     strings.Builder
	value   int
	scanned int
	failed  bool
	ended   bool
	emitted strings.Builder
}

// NewPartial returns a reader for the named field.
func NewPartial(field string) *Partial {
	return &Partial{field: field}
}

// Write takes the next piece and returns the text that became complete.
func (partial *Partial) Write(piece string) string {
	partial.raw.WriteString(piece)

	if partial.failed || partial.ended || !partial.open() {
		return ""
	}

	raw := partial.raw.String()
	end := partial.scanned

	for end < len(raw) {
		step := unit(raw[end:])
		if raw[end] == '"' {
			partial.ended = true

			break
		}

		if step == 0 {
			break
		}

		end += step
	}

	text := gjson.Parse(`"` + raw[partial.scanned:end] + `"`).String()
	partial.scanned = end
	partial.emitted.WriteString(text)

	return text
}

// Finish returns the text that was not passed on yet, and all of it. JSON
// that was cut off gives what had arrived.
func (partial *Partial) Finish() (rest, whole string) {
	raw := partial.raw.String()
	whole = partial.emitted.String()

	if !scan.Valid([]byte(raw)) {
		return "", whole
	}

	if value := gjson.Get(raw, partial.field); value.Type == gjson.String {
		whole = value.String()
	} else {
		// The model ignored the schema. Its answer is still the best there is.
		whole = raw
	}

	return strings.TrimPrefix(whole, partial.emitted.String()), whole
}

// open finds the start of the value. Another layout than {"field":"... is
// left to Finish.
func (partial *Partial) open() bool {
	if partial.value > 0 {
		return true
	}

	rest := partial.raw.String()
	size := len(rest)

	for _, token := range []string{"{", `"` + partial.field + `"`, ":", `"`} {
		rest = strings.TrimLeft(rest, " \t\r\n")
		if len(rest) < len(token) {
			partial.failed = !strings.HasPrefix(token, rest)

			return false
		}

		after, found := strings.CutPrefix(rest, token)
		if !found {
			partial.failed = true

			return false
		}

		rest = after
	}

	partial.value = size - len(rest)
	partial.scanned = partial.value

	return true
}

// unit returns the length of the next character or escape sequence, and 0
// when it is not complete yet.
func unit(raw string) int {
	if raw[0] != '\\' {
		return 1
	}

	if len(raw) < 2 {
		return 0
	}

	if raw[1] != 'u' {
		return 2
	}

	const size = 6
	if len(raw) < size {
		return 0
	}

	// The second half of a surrogate pair belongs to the first.
	if high := strings.ToLower(raw[2:4]); high < "d8" || high > "db" {
		return size
	}

	switch {
	case len(raw) >= 2*size:
		if raw[size] == '\\' && raw[size+1] == 'u' {
			return 2 * size
		}

		return size
	case strings.HasPrefix(raw[size:], `\u`), raw[size:] == `\`, raw[size:] == "":
		return 0
	default:
		return size
	}
}
