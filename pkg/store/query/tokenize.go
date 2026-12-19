package query

import (
	"strings"
	"unicode"
)

// token is a part of the query between spaces, with its quotes resolved.
type token struct {
	// name is what comes before the first colon outside quotes.
	name  string
	named bool

	// values are the texts between the commas. Without a name, there is one.
	values       []string
	unterminated bool
}

func tokenize(text string) []token {
	var tokens []token

	runes := []rune(text)

	for index := 0; index < len(runes); index++ {
		if unicode.IsSpace(runes[index]) {
			continue
		}

		var part token

		part, index = readToken(runes, index)
		tokens = append(tokens, part)
	}

	return tokens
}

// readToken reads up to the next space outside quotes and returns where that
// is.
func readToken(runes []rune, index int) (token, int) {
	var (
		part    token
		current strings.Builder
		quoted  bool
	)

	take := func() string {
		defer current.Reset()

		return current.String()
	}

	for ; index < len(runes); index++ {
		char := runes[index]

		switch {
		case quoted && char == '\\' && index+1 < len(runes) && (runes[index+1] == '"' || runes[index+1] == '\\'):
			index++
			current.WriteRune(runes[index])
		case char == '"':
			quoted = !quoted
		case quoted:
			current.WriteRune(char)
		case unicode.IsSpace(char):
			part.values = append(part.values, take())

			return part, index
		case char == ':' && !part.named:
			part.name, part.named = strings.ToLower(take()), true
		case char == ',' && part.named:
			part.values = append(part.values, take())
		default:
			current.WriteRune(char)
		}
	}

	part.values = append(part.values, take())
	part.unterminated = quoted

	return part, index
}
