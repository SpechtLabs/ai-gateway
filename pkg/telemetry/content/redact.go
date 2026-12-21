package content

import (
	"encoding/json"
	"io"
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/spechtlabs/ai-gateway/pkg/guard/secret"
)

// The texts that take the place of personal data.
const (
	replacedEmail = "[EMAIL]"
	replacedPhone = "[PHONE]"
	replacedName  = "[NAME]"

	// omitted replaces files, signatures and encrypted content. Nobody can
	// read those in a trace.
	omitted = "[OMITTED]"
)

const (
	// shortestName is the length from which a name is found in any case.
	// Shorter ones, such as `Li`, have to be written the same way.
	shortestName = 3

	// leastPhoneDigits and mostPhoneDigits bound a phone number. E.164
	// allows 15 digits.
	leastPhoneDigits = 7
	mostPhoneDigits  = 15

	// margin is longer than any address, number or name. A long text is
	// redacted this far beyond its end, and then shortened by as much, so
	// nothing is left of one that the cut went through.
	margin = 512
)

var (
	emailPattern = regexp.MustCompile(`[\p{L}\p{N}._%+\-]+@[\p{L}\p{N}\-]+(?:\.[\p{L}\p{N}\-]+)+`)
	phonePattern = regexp.MustCompile(`(?:\+|\()?[0-9](?:[ ().\-/]{0,2}[0-9]){6,}`)
	datePattern  = regexp.MustCompile(`^(?:19|20)[0-9]{2}[-./][0-9]{2}[-./][0-9]{2}`)
)

// redactor removes secrets and personal data of one request.
type redactor struct {
	scanner *secret.Scanner
	names   *regexp.Regexp

	// left is how many bytes will still be recorded. Requests are often a
	// hundred times longer than that, and these searches are slow.
	left int
}

// Redact returns a document without secrets, e-mail addresses, phone
// numbers and the person's names, as the mode `redacted` records it. At most
// limit bytes of its texts are kept. The document is JSON, a whole stream of
// events or a plain text. Without a scanner nothing is returned: when in
// doubt, nothing is kept.
func Redact(scanner *secret.Scanner, person Person, text string, limit int) string {
	if scanner == nil {
		return ""
	}

	return newRedactor(scanner, person, limit).document(text)
}

func newRedactor(scanner *secret.Scanner, person Person, limit int) *redactor {
	return &redactor{scanner: scanner, names: namePattern(person.Names), left: limit}
}

// namePattern returns an expression for the names and their parts, or nil.
// `eva.example@example.com` gives the parts `eva` and `example`.
func namePattern(names []string) *regexp.Regexp {
	words := make([]string, 0, len(names))

	for _, name := range names {
		local, _, _ := strings.Cut(strings.TrimSpace(name), "@")
		words = append(words, local)
		words = append(words, strings.FieldsFunc(local, func(char rune) bool { return !unicode.IsLetter(char) })...)
	}

	// The longest first, so that a full name becomes one placeholder.
	slices.SortFunc(words, func(left, right string) int {
		if len(left) != len(right) {
			return len(right) - len(left)
		}

		return strings.Compare(left, right)
	})

	var alternatives []string

	for _, word := range slices.Compact(words) {
		switch length := utf8.RuneCountInString(word); {
		case length >= shortestName:
			alternatives = append(alternatives, "(?i:"+regexp.QuoteMeta(word)+")")
		case length > 1:
			alternatives = append(alternatives, regexp.QuoteMeta(word))
		}
	}

	if len(alternatives) == 0 {
		return nil
	}

	return regexp.MustCompile(strings.Join(alternatives, "|"))
}

// document redacts JSON, a stream of events or a plain text.
func (redactor *redactor) document(text string) string {
	// Some secrets are only recognized by the field they are in, so they are
	// searched before the JSON is taken apart, and again in every text.
	text = redactor.secrets(text)

	if value, isJSON := decode(text); isJSON {
		return encode(redactor.value("", value))
	}

	if isStream(text) {
		blocks := assemble(text)
		for index, block := range blocks {
			blocks[index] = redactor.text(block)
		}

		return encode(blocks)
	}

	return redactor.text(text)
}

// value redacts decoded JSON. Field names are redacted too, because tools
// may use any text as one.
func (redactor *redactor) value(key string, value any) any {
	switch typed := value.(type) {
	case string:
		if unreadable(key, typed) {
			return omitted
		}

		return redactor.text(typed)
	case []any:
		for index, element := range typed {
			typed[index] = redactor.value(key, element)
		}

		return typed
	case map[string]any:
		result := make(map[string]any, len(typed))

		// In the order in which they are written, because the first ones use
		// up what may be recorded.
		for _, name := range slices.Sorted(maps.Keys(typed)) {
			result[redactor.text(name)] = redactor.value(name, typed[name])
		}

		return result
	case json.Number:
		// A phone number can be a number as well.
		if clean := redactor.text(typed.String()); clean != typed.String() {
			return clean
		}

		return typed
	default:
		return value
	}
}

// unreadable reports whether a string is a file, a signature or encrypted.
func unreadable(key, text string) bool {
	switch key {
	case "encrypted_content", "encrypted_index", "encrypted_stdout", "signature", "thought_signature", "file_data":
		return text != ""
	case "data", "result":
		const longestWord = 200

		return len(text) > longestWord && !strings.ContainsAny(text, " \n")
	default:
		return strings.HasPrefix(text, "data:") && strings.Contains(text, ";base64,")
	}
}

// text redacts one text. Secrets go first, because a connection string
// looks like an e-mail address.
func (redactor *redactor) text(text string) string {
	if text == "" {
		return text
	}

	if redactor.left <= 0 {
		return cutMark
	}

	text = redactor.secrets(text)

	// Arguments of tools are JSON inside a string, and their escapes could
	// hide something.
	if nested, isJSON := decode(text); isJSON && strings.ContainsAny(text, `{[`) {
		return encode(redactor.value("", nested))
	}

	isCut := len(text) > redactor.left+margin
	if isCut {
		text = strings.ToValidUTF8(text[:redactor.left+margin], "")
	}

	text = redactor.personal(text)
	if isCut {
		text = cut(text, max(0, len(text)-margin)+len(cutMark))
	}

	redactor.left -= len(text)

	return text
}

// personal replaces personal data.
func (redactor *redactor) personal(text string) string {
	if strings.Contains(text, "@") {
		text = emailPattern.ReplaceAllString(text, replacedEmail)
	}

	text = replace(text, phonePattern, replacedPhone, isPhone)

	if redactor.names != nil {
		text = replace(text, redactor.names, replacedName, isWord)
	}

	return text
}

// secrets replaces the secrets in a text.
func (redactor *redactor) secrets(text string) string {
	raw := []byte(text)

	return string(redactor.scanner.Redact(raw, redactor.scanner.ScanText(raw).Findings))
}

// replace replaces the matches that the function accepts.
func replace(text string, pattern *regexp.Regexp, replacement string, accept func(text string, start, end int) bool) string {
	var result strings.Builder

	position := 0

	for _, match := range pattern.FindAllStringIndex(text, -1) {
		if !accept(text, match[0], match[1]) {
			continue
		}

		result.WriteString(text[position:match[0]])
		result.WriteString(replacement)
		position = match[1]
	}

	result.WriteString(text[position:])

	return result.String()
}

// isPhone tells phone numbers from other numbers. Digits without a `+`, a
// leading zero or anything in between are more likely a time or an ID.
func isPhone(text string, start, end int) bool {
	number := text[start:end]
	digits := 0

	for _, char := range number {
		if char >= '0' && char <= '9' {
			digits++
		}
	}

	if digits < leastPhoneDigits || digits > mostPhoneDigits || !isWord(text, start, end) || datePattern.MatchString(number) {
		return false
	}

	return digits != len(number) || number[0] == '0'
}

// isWord reports whether no letter or digit touches a match.
func isWord(text string, start, end int) bool {
	before, _ := utf8.DecodeLastRuneInString(text[:start])
	after, _ := utf8.DecodeRuneInString(text[end:])

	return !isLetterOrDigit(before) && !isLetterOrDigit(after)
}

func isLetterOrDigit(char rune) bool {
	return char != utf8.RuneError && (unicode.IsLetter(char) || unicode.IsDigit(char))
}

// decode reads one JSON document and keeps numbers as they are.
func decode(text string) (any, bool) {
	decoder := json.NewDecoder(strings.NewReader(text))
	decoder.UseNumber()

	var value any
	if decodeErr := decoder.Decode(&value); decodeErr != nil {
		return nil, false
	}

	_, extraErr := decoder.Token()

	return value, extraErr == io.EOF //nolint:errorlint // The decoder returns it unwrapped.
}

// encode writes JSON with sorted fields.
func encode(value any) string {
	var result strings.Builder

	encoder := json.NewEncoder(&result)
	encoder.SetEscapeHTML(false)

	if encodeErr := encoder.Encode(value); encodeErr != nil {
		return omitted
	}

	return strings.TrimSuffix(result.String(), "\n")
}
