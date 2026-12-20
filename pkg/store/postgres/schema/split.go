package schema

import "strings"

// Split cuts a script into its statements, at the semicolons that are not
// inside a text, a quoted name, a comment or a `$$` body. Comments stay with
// the statement that follows them.
func Split(script string) []string {
	var (
		statements []string
		start      int
	)

	for position := 0; position < len(script); {
		if script[position] == ';' {
			statements = appendStatement(statements, script[start:position])
			position++
			start = position

			continue
		}

		position = skip(script, position)
	}

	return appendStatement(statements, script[start:])
}

// appendStatement leaves out what holds nothing but comments.
func appendStatement(statements []string, text string) []string {
	for line := range strings.SplitSeq(text, "\n") {
		line = strings.TrimSpace(line)
		if line != "" && !strings.HasPrefix(line, "--") {
			return append(statements, strings.TrimSpace(text))
		}
	}

	return statements
}

// skip returns the position after whatever starts here: a single character,
// or a whole text, quoted name, comment or `$$` body.
func skip(script string, position int) int {
	rest := script[position:]

	switch {
	case rest[0] == '\'':
		return position + quoted(rest, '\'')
	case rest[0] == '"':
		return position + quoted(rest, '"')
	case strings.HasPrefix(rest, "--"):
		return position + until(rest, "\n", 2)
	case strings.HasPrefix(rest, "/*"):
		return position + until(rest, "*/", 2)
	case rest[0] == '$':
		return position + dollar(rest)
	default:
		return position + 1
	}
}

// quoted returns the length of a text or a quoted name. A doubled quote
// inside of it ends one and starts the next, which comes to the same.
func quoted(rest string, quote byte) int {
	end := strings.IndexByte(rest[1:], quote)
	if end < 0 {
		return len(rest)
	}

	return end + 2
}

// until returns the length up to and including the end mark.
func until(rest, end string, from int) int {
	found := strings.Index(rest[from:], end)
	if found < 0 {
		return len(rest)
	}

	return from + found + len(end)
}

// dollar returns the length of a body such as `$$ … $$` or `$do$ … $do$`, or
// 1 when the dollar sign starts none, as in `$1`.
func dollar(rest string) int {
	closing := strings.IndexByte(rest[1:], '$')
	if closing < 0 {
		return 1
	}

	tag := rest[:closing+2]
	for _, letter := range tag[1 : len(tag)-1] {
		if letter != '_' && (letter < 'a' || letter > 'z') && (letter < 'A' || letter > 'Z') {
			return 1
		}
	}

	return until(rest, tag, len(tag))
}
