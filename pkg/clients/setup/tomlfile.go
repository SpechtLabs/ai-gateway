package setup

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2"
	humane "github.com/sierrasoftworks/humane-errors-go"
)

// TOMLFile edits a TOML document line by line. Every line the caller
// doesn't ask to change stays, with its comments, its order and its line
// ends. A program that keeps its settings in TOML uses it in Apply and
// Remove.
//
// A table is named as in its header, such as "model_providers.aigw"; the
// lines before the first header are the table "". Values are given and
// returned as TOML text, such as `"aigw"` or `["token"]`.
type TOMLFile struct {
	lines   []string
	mark    string
	newline string
	title   string
}

// tomlLine is what a line of the document is.
type tomlLine struct {
	// table is the table the line is in, or the one it starts.
	table string

	// header is set for a line such as `[tui]`.
	header bool

	// key is the name the line sets, if it starts a pair.
	key string

	// more is set for the further lines of a value that spans several.
	more bool

	// equals and comment are the positions of `=` and `#`, or -1.
	equals, comment int
}

// tomlState is what a line leaves open for the next one.
type tomlState struct {
	// quote is the `"""` or `'''` of a string that is still open.
	quote string

	// depth counts the arrays and inline tables that are still open.
	depth int
}

// OpenTOML reads a document. title names the file in errors, such as
// "Codex's configuration file".
func OpenTOML(existing []byte, title string) (*TOMLFile, humane.Error) {
	file := &TOMLFile{newline: "\n", title: title}
	text := string(existing)

	if strings.HasPrefix(text, byteOrderMark) {
		file.mark, text = byteOrderMark, text[len(byteOrderMark):]
	}

	if checkErr := file.check(text); checkErr != nil {
		return nil, checkErr
	}

	if strings.Contains(text, "\r\n") {
		file.newline = "\r\n"
	}

	if strings.TrimSpace(text) == "" {
		return file, nil
	}

	for line := range strings.SplitSeq(strings.TrimSuffix(text, "\n"), "\n") {
		file.lines = append(file.lines, strings.TrimSuffix(line, "\r"))
	}

	return file, nil
}

// Bytes returns the document. One without lines has no bytes.
func (file *TOMLFile) Bytes() []byte {
	if len(file.lines) == 0 {
		return nil
	}

	return []byte(file.mark + strings.Join(file.lines, file.newline) + file.newline)
}

// Check parses the document as it is now. Call it after the last edit: a
// file that fails must not be written, because the program couldn't start
// with it.
func (file *TOMLFile) Check() humane.Error {
	return file.check(strings.Join(file.lines, "\n"))
}

// Decode reads the document as it is now into a value, to check that an
// edit had the effect it should have.
func (file *TOMLFile) Decode(target any) humane.Error {
	if decodeErr := toml.Unmarshal([]byte(strings.Join(file.lines, "\n")), target); decodeErr != nil {
		return humane.Wrap(decodeErr, file.title+" can't be read as TOML.", "Repair the file, or move it away, then run the command again.")
	}

	return nil
}

// Value returns what a key of a table is set to, as it is written.
func (file *TOMLFile) Value(table, key string) (string, bool) {
	lines := file.classify()

	position := find(lines, table, key)
	if position < 0 {
		return "", false
	}

	parts := make([]string, 0, 1)

	for current := position; current < len(lines) && (current == position || lines[current].more); current++ {
		text := file.lines[current]
		if lines[current].comment >= 0 {
			text = text[:lines[current].comment]
		}

		if current == position {
			text = text[lines[current].equals+1:]
		}

		parts = append(parts, strings.TrimSpace(text))
	}

	return strings.Join(parts, " "), true
}

// Set writes a key of a table. A pair that is there keeps its place and its
// comment. A table that is missing is added at the end, or below the table
// it belongs to.
func (file *TOMLFile) Set(table, key, value string) {
	if current, isSet := file.Value(table, key); isSet && current == value {
		return
	}

	lines := file.classify()

	if position := find(lines, table, key); position >= 0 {
		file.replace(lines, position, value)

		return
	}

	pair := key + " = " + value

	if table == "" {
		file.addToRoot(lines, pair)

		return
	}

	if last := lastLine(lines, func(line tomlLine) bool { return line.table == table }); last >= 0 {
		file.lines = slices.Insert(file.lines, file.afterContent(last)+1, pair)

		return
	}

	// A table that is new goes below its parent and the parent's other
	// tables, or to the end of the file.
	parent := table[:max(strings.LastIndex(table, "."), 0)]
	position := len(file.lines)

	if last := lastLine(lines, func(line tomlLine) bool { return parent != "" && within(line.table, parent) }); last >= 0 {
		position = file.afterContent(last) + 1
	}

	added := []string{"[" + table + "]", pair}
	if position > 0 {
		added = slices.Insert(added, 0, "")
	}

	if position < len(file.lines) && strings.TrimSpace(file.lines[position]) != "" {
		added = append(added, "")
	}

	file.lines = slices.Insert(file.lines, position, added...)
}

// Remove takes a key out of a table.
func (file *TOMLFile) Remove(table, key string) {
	lines := file.classify()

	position := find(lines, table, key)
	if position < 0 {
		return
	}

	file.lines = slices.Delete(file.lines, position, valueEnd(lines, position))
}

// RemoveTable takes out a table and the tables below it.
func (file *TOMLFile) RemoveTable(table string) {
	lines := file.classify()
	kept := make([]string, 0, len(file.lines))

	for position, line := range file.lines {
		if lines[position].table != "" && within(lines[position].table, table) {
			continue
		}

		// Where a table left, two blank lines would meet.
		if strings.TrimSpace(line) == "" && (len(kept) == 0 || strings.TrimSpace(kept[len(kept)-1]) == "") {
			continue
		}

		kept = append(kept, line)
	}

	for len(kept) > 0 && strings.TrimSpace(kept[len(kept)-1]) == "" {
		kept = kept[:len(kept)-1]
	}

	file.lines = kept
}

// replace writes a new value into the pair at a position.
func (file *TOMLFile) replace(lines []tomlLine, position int, value string) {
	line := file.lines[position]
	written := strings.TrimRight(line[:lines[position].equals], " \t") + " = " + value

	// The comment of the last line of the value is the one that stays.
	end := valueEnd(lines, position)
	if last := lines[end-1]; last.comment >= 0 {
		written += " " + file.lines[end-1][last.comment:]
	}

	file.lines = slices.Replace(file.lines, position, end, written)
}

// addToRoot adds a pair to the lines before the first table: below the last
// pair there, or below the comment that starts the file.
func (file *TOMLFile) addToRoot(lines []tomlLine, pair string) {
	if last := lastLine(lines, func(line tomlLine) bool { return line.table == "" && (line.key != "" || line.more) }); last >= 0 {
		file.lines = slices.Insert(file.lines, last+1, pair)

		return
	}

	position := 0
	for position < len(lines) && lines[position].table == "" && strings.HasPrefix(strings.TrimSpace(file.lines[position]), "#") {
		position++
	}

	added := []string{pair}
	if position < len(file.lines) && strings.TrimSpace(file.lines[position]) != "" {
		added = append(added, "")
	}

	file.lines = slices.Insert(file.lines, position, added...)
}

// afterContent returns the last line at or before a position that isn't
// blank, so that an addition lands above the gap to the next table.
func (file *TOMLFile) afterContent(position int) int {
	for position > 0 && strings.TrimSpace(file.lines[position]) == "" {
		position--
	}

	return position
}

func (file *TOMLFile) check(text string) humane.Error {
	var probe map[string]any
	if decodeErr := toml.Unmarshal([]byte(text), &probe); decodeErr != nil {
		return humane.Wrap(decodeErr, file.title+" isn't valid TOML.",
			"Repair the file, or move it away, then run the command again.", "`aigw setup --dry-run` shows the entries to add by hand.")
	}

	return nil
}

// classify says what every line is. A line that looks like a header or a
// pair inside a string or an array of several lines is neither.
func (file *TOMLFile) classify() []tomlLine {
	lines := make([]tomlLine, len(file.lines))
	state := tomlState{}
	table := ""

	for position, text := range file.lines {
		line := tomlLine{table: table, more: state.quote != "" || state.depth > 0}
		trimmed := strings.TrimSpace(text)

		line.equals, line.comment = scanLine(text, &state)

		switch {
		case line.more:
		case strings.HasPrefix(trimmed, "["):
			end := len(text)
			if line.comment >= 0 {
				end = line.comment
			}

			table = name(strings.Trim(strings.TrimSpace(text[:end]), "[]"))
			line.table, line.header = table, true
		case line.equals >= 0:
			line.key = name(text[:line.equals])
		}

		lines[position] = line
	}

	return lines
}

// scanLine walks one line and returns where its first `=` and its comment
// are. It follows strings, arrays and inline tables, which can hide both
// and can go on in the next line.
func scanLine(text string, state *tomlState) (int, int) {
	equals := -1
	started := state.quote == "" && state.depth == 0

	for position := 0; position < len(text); {
		rest := text[position:]

		switch {
		case state.quote != "":
			position += scanOpen(rest, state)
		case rest[0] == '#':
			return equals, position
		case strings.HasPrefix(rest, `"""`), strings.HasPrefix(rest, `'''`):
			state.quote = rest[:3]
			position += 3
		case rest[0] == '"', rest[0] == '\'':
			position += scanQuoted(rest)
		case rest[0] == '[', rest[0] == '{':
			state.depth++
			position++
		case rest[0] == ']', rest[0] == '}':
			state.depth = max(state.depth-1, 0)
			position++
		case rest[0] == '=' && equals < 0 && started && state.depth == 0:
			equals = position
			position++
		default:
			position++
		}
	}

	return equals, -1
}

// scanOpen moves on inside a string of several lines, and closes it where
// it ends. It returns how far it got.
func scanOpen(rest string, state *tomlState) int {
	if state.quote == `"""` && rest[0] == '\\' {
		return min(2, len(rest))
	}

	if strings.HasPrefix(rest, state.quote) {
		state.quote = ""

		return 3
	}

	return 1
}

// scanQuoted returns the length of the string of one line that starts the
// text.
func scanQuoted(rest string) int {
	for position := 1; position < len(rest); position++ {
		switch {
		case rest[0] == '"' && rest[position] == '\\':
			position++
		case rest[position] == rest[0]:
			return position + 1
		}
	}

	return len(rest)
}

// name writes a key or the name of a table in one way: without the white
// space and the quotes its parts may have.
func name(written string) string {
	var parts []string

	start := 0

	for position := 0; position <= len(written); {
		if position == len(written) || written[position] == '.' {
			parts = append(parts, strings.Trim(strings.TrimSpace(written[start:position]), `"'`))
			start = position + 1
			position++

			continue
		}

		if written[position] == '"' || written[position] == '\'' {
			position += scanQuoted(written[position:])

			continue
		}

		position++
	}

	return strings.Join(parts, ".")
}

// find returns the line that sets a key of a table, or -1.
func find(lines []tomlLine, table, key string) int {
	return slices.IndexFunc(lines, func(line tomlLine) bool { return !line.header && line.table == table && line.key == key })
}

// valueEnd returns the line after the last line of the pair at a position.
func valueEnd(lines []tomlLine, position int) int {
	end := position + 1
	for end < len(lines) && lines[end].more {
		end++
	}

	return end
}

// lastLine returns the last line that matches, or -1.
func lastLine(lines []tomlLine, matches func(tomlLine) bool) int {
	for position, line := range slices.Backward(lines) {
		if matches(line) {
			return position
		}
	}

	return -1
}

// within reports whether a table is the other one or below it.
func within(table, other string) bool {
	return table == other || strings.HasPrefix(table, other+".")
}

// TOMLString writes a string as TOML. JSON's escapes are valid in TOML's
// basic strings.
func TOMLString(value string) string {
	encoded, _ := json.Marshal(value) //nolint:errchkjson // A string always has a JSON form.

	return strings.NewReplacer(`<`, "<", `>`, ">", `&`, "&").Replace(string(encoded))
}
