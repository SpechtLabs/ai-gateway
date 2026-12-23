package setup

import (
	"bytes"
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"
)

// byteOrderMark starts some files that Windows editors wrote.
const byteOrderMark = "\xef\xbb\xbf"

// JSONFile edits a JSON document where it stands. Every byte the caller
// doesn't ask to change stays: the order of the keys, the indentation, the
// way strings and numbers are written, the line ends. A program that keeps
// its settings in JSON uses it in Apply and Remove.
//
// A path names a value: the keys of objects, and the positions in arrays as
// decimal numbers, such as "modelPicker", "options", "0", "label".
type JSONFile struct {
	text    []byte
	mark    string
	newline string
	unit    string
}

// span is a value in the text, with the members it holds.
type span struct {
	kind       byte
	start, end int
	items      []member
}

// member is an entry of an object or an array.
type member struct {
	key   string
	start int
	value span
}

// OpenJSON reads a document. An empty one is an empty object. title names
// the file in errors, such as "Claude Code's settings file".
func OpenJSON(existing []byte, title string) (*JSONFile, humane.Error) {
	return open(existing, title, false)
}

// OpenJSONC reads a document of a program that allows comments and a comma
// after the last member, which editors call JSONC. Both stay where they
// are.
func OpenJSONC(existing []byte, title string) (*JSONFile, humane.Error) {
	return open(existing, title, true)
}

func open(existing []byte, title string, relaxed bool) (*JSONFile, humane.Error) {
	file := &JSONFile{newline: "\n", unit: "  "}

	if bytes.HasPrefix(existing, []byte(byteOrderMark)) {
		file.mark, existing = byteOrderMark, existing[len(byteOrderMark):]
	}

	if len(bytes.TrimSpace(existing)) == 0 {
		file.text = []byte("{}\n")

		return file, nil
	}

	strict := existing
	if relaxed {
		strict = plain(existing)
	}

	var probe any
	if decodeErr := json.Unmarshal(strict, &probe); decodeErr != nil {
		return nil, humane.Wrap(decodeErr, title+" isn't valid JSON.",
			"Repair the file, or move it away, then run the command again.", "`aigw setup --dry-run` shows the entries to add by hand.")
	}

	if _, isObject := probe.(map[string]any); !isObject {
		return nil, humane.New(title+" doesn't hold a JSON object.", "Repair the file, or move it away, then run the command again.")
	}

	file.text = bytes.Clone(existing)

	if bytes.Contains(existing, []byte("\r\n")) {
		file.newline = "\r\n"
	}

	file.unit = indentOf(existing)

	return file, nil
}

// Bytes returns the document.
func (file *JSONFile) Bytes() []byte {
	return append([]byte(file.mark), file.text...)
}

// Empty reports whether the document is an object without members.
func (file *JSONFile) Empty() bool {
	return len(file.root().items) == 0
}

// String returns the string at the path.
func (file *JSONFile) String(path ...string) (string, bool) {
	found, exists := file.find(path)
	if !exists || found.kind != '"' {
		return "", false
	}

	var value string
	if decodeErr := json.Unmarshal(file.text[found.start:found.end], &value); decodeErr != nil {
		return "", false
	}

	return value, true
}

// Raw returns the value at the path as it is written.
func (file *JSONFile) Raw(path ...string) (string, bool) {
	found, exists := file.find(path)
	if !exists {
		return "", false
	}

	return string(file.text[found.start:found.end]), true
}

// Len returns the number of members of the object or array at the path.
func (file *JSONFile) Len(path ...string) int {
	found, _ := file.find(path)

	return len(found.items)
}

// Keys returns the names of the members of the object at the path, in the
// order they are written.
func (file *JSONFile) Keys(path ...string) []string {
	found, exists := file.find(path)
	if !exists || found.kind != '{' {
		return nil
	}

	names := make([]string, 0, len(found.items))
	for _, item := range found.items {
		names = append(names, item.key)
	}

	return names
}

// Set writes a value at the path. Objects on the way that are missing are
// made; a value on the way that is no object or array is replaced by one.
// A string that already has the value stays as it is written.
func (file *JSONFile) Set(value any, path ...string) {
	if current, isString := file.String(path...); isString && current == value {
		return
	}

	file.put(path, func(indent string, inline bool) string { return file.encode(value, indent, inline) })
}

// SetRaw writes a value that is already JSON, such as one Raw returned.
func (file *JSONFile) SetRaw(raw string, path ...string) {
	file.put(path, func(string, bool) string { return raw })
}

// Append adds a value to the array at the path, and makes the array if it
// is missing.
func (file *JSONFile) Append(value any, path ...string) {
	found, exists := file.find(path)
	if !exists || found.kind != '[' {
		file.Set([]any{value}, path...)

		return
	}

	file.insert(found, "", func(indent string, inline bool) string { return file.encode(value, indent, inline) })
}

// Remove takes out the value at the path. Whatever held it stays, even when
// it is empty now.
func (file *JSONFile) Remove(path ...string) {
	if len(path) == 0 {
		return
	}

	parent, exists := file.find(path[:len(path)-1])
	if !exists {
		return
	}

	position := index(parent, path[len(path)-1])
	if position < 0 {
		return
	}

	items := parent.items
	if len(items) == 1 {
		file.splice(parent.start+1, parent.end-1, "")

		return
	}

	if file.removeLines(items, position) {
		return
	}

	if position == 0 {
		file.splice(items[0].start, items[1].start, "")

		return
	}

	file.splice(items[position-1].value.end, items[position].value.end, "")
}

// removeLines takes out a member that has its lines to itself, with the
// comment behind it, and reports whether it did. The comments around other
// members stay that way.
func (file *JSONFile) removeLines(items []member, position int) bool {
	item := items[position]
	first := bytes.LastIndexByte(file.text[:item.start], '\n') + 1

	comma, tail := trailing(file.text, item.value.end)

	end := tail
	for end < len(file.text) && (file.text[end] == ' ' || file.text[end] == '\t' || file.text[end] == '\r') {
		end++
	}

	if len(bytes.TrimSpace(file.text[first:item.start])) > 0 || end >= len(file.text) || file.text[end] != '\n' {
		return false
	}

	file.splice(first, end+1, "")

	// The member before the last one loses its comma, unless the file puts
	// one after every member.
	if position == len(items)-1 && comma < 0 {
		if before, _ := trailing(file.text, items[position-1].value.end); before >= 0 {
			file.splice(before, before+1, "")
		}
	}

	return true
}

// trailing looks at what follows a value in its line. It returns the
// position of the comma, or -1, and where the comma and a comment in the
// same line end.
func trailing(text []byte, end int) (int, int) {
	comma, tail := -1, end

	position := skipBlanks(text, end)
	if position < len(text) && text[position] == ',' {
		comma, tail = position, position+1
	}

	position = skipBlanks(text, tail)

	switch {
	case bytes.HasPrefix(text[position:], []byte("//")):
		tail = position + len(bytes.TrimRight(line(text[position:]), "\r"))
	case bytes.HasPrefix(text[position:], []byte("/*")):
		if closes := bytes.Index(line(text[position:]), []byte("*/")); closes >= 0 {
			tail = position + closes + len("*/")
		}
	}

	return comma, tail
}

// line returns the text up to the end of its first line.
func line(text []byte) []byte {
	first, _, _ := bytes.Cut(text, []byte("\n"))

	return first
}

func skipBlanks(text []byte, position int) int {
	for position < len(text) && (text[position] == ' ' || text[position] == '\t') {
		position++
	}

	return position
}

// writer returns a value as text, for a place with an indentation, or for
// a place inside a line.
type writer func(indent string, inline bool) string

// put writes at the path what write returns for the place.
func (file *JSONFile) put(path []string, write writer) {
	current := file.root()

	for depth, name := range path {
		position := index(current, name)
		last := depth == len(path)-1

		if position < 0 {
			rest := path[depth+1:]

			file.insert(current, name, func(indent string, inline bool) string {
				return file.nest(rest, indent, inline, write)
			})

			return
		}

		next := current.items[position].value

		if last || next.kind != '{' && next.kind != '[' {
			rest := path[depth+1:]
			start := current.items[position].start
			inline := len(bytes.TrimSpace(file.text[bytes.LastIndexByte(file.text[:start], '\n')+1:start])) > 0

			file.splice(next.start, next.end, file.nest(rest, file.indentAt(start), inline, write))

			return
		}

		current = next
	}
}

// nest wraps what write returns into one object for each name.
func (file *JSONFile) nest(names []string, indent string, inline bool, write writer) string {
	if len(names) == 0 {
		return write(indent, inline)
	}

	if inline {
		return "{" + quoted(names[0]) + ": " + file.nest(names[1:], indent, inline, write) + "}"
	}

	inner := indent + file.unit

	return "{" + file.newline + inner + quoted(names[0]) + ": " + file.nest(names[1:], inner, inline, write) + file.newline + indent + "}"
}

// insert adds a member at the end of an object or an array, in the style of
// the members that are there: one on each line, or all in one.
func (file *JSONFile) insert(holder span, name string, write writer) {
	label := ""
	if holder.kind == '{' {
		label = quoted(name) + ": "
	}

	if len(holder.items) == 0 {
		outer := file.indentAt(holder.start)
		inner := outer + file.unit

		file.splice(holder.start+1, holder.end-1, file.newline+inner+label+write(inner, false)+file.newline+outer)

		return
	}

	last := holder.items[len(holder.items)-1]

	// A comma after the last member is the file's style and stays the last
	// thing; a comment in the line stays with the member it stands behind.
	comma, tail := trailing(file.text, last.value.end)

	closing := ""
	if comma >= 0 {
		closing = ","
	}

	// A member that starts its own line sets the style for the next one.
	added := " " + label + write("", true) + closing

	before := file.text[:last.start]
	if trimmed := bytes.TrimRight(before, " \t"); bytes.HasSuffix(trimmed, []byte("\n")) {
		indent := string(before[len(trimmed):])
		added = file.newline + indent + label + write(indent, false) + closing
	}

	file.splice(tail, tail, added)

	if comma < 0 {
		file.splice(last.value.end, last.value.end, ",")
	}
}

// find walks the path.
func (file *JSONFile) find(path []string) (span, bool) {
	current := file.root()

	for _, name := range path {
		position := index(current, name)
		if position < 0 {
			return span{}, false
		}

		current = current.items[position].value
	}

	return current, true
}

// root reads the whole document again. The files are small, and after an
// edit every position has moved.
func (file *JSONFile) root() span {
	value, _ := scanValue(file.text, 0)

	return value
}

// splice replaces a part of the text.
func (file *JSONFile) splice(start, end int, replacement string) {
	text := make([]byte, 0, len(file.text)+len(replacement))
	text = append(text, file.text[:start]...)
	text = append(text, replacement...)
	file.text = append(text, file.text[end:]...)
}

// indentAt returns the white space that starts the line of a position.
func (file *JSONFile) indentAt(position int) string {
	line := file.text[bytes.LastIndexByte(file.text[:position], '\n')+1 : position]

	return string(line[:len(line)-len(bytes.TrimLeft(line, " \t"))])
}

// encode writes a value the way the document is written. Unlike
// json.Marshal it leaves `&`, `<` and `>` alone, as the programs do.
func (file *JSONFile) encode(value any, indent string, inline bool) string {
	var written bytes.Buffer

	encoder := json.NewEncoder(&written)
	encoder.SetEscapeHTML(false)

	if !inline {
		encoder.SetIndent(indent, file.unit)
	}

	if encodeErr := encoder.Encode(value); encodeErr != nil {
		return "null"
	}

	return strings.ReplaceAll(strings.TrimRight(written.String(), "\n"), "\n", file.newline)
}

// index finds a member: the last one with the key in an object, or the
// position in an array.
func index(holder span, name string) int {
	if holder.kind == '[' {
		position, parseErr := strconv.Atoi(name)
		if parseErr != nil || position < 0 || position >= len(holder.items) {
			return -1
		}

		return position
	}

	for position, item := range slices.Backward(holder.items) {
		if item.key == name {
			return position
		}
	}

	return -1
}

// quoted writes a key.
func quoted(name string) string {
	var written bytes.Buffer

	encoder := json.NewEncoder(&written)
	encoder.SetEscapeHTML(false)

	if encodeErr := encoder.Encode(name); encodeErr != nil {
		return `""`
	}

	return strings.TrimRight(written.String(), "\n")
}

// indentOf finds what one level of indentation is in the document: the
// white space before the first member that starts a line.
func indentOf(text []byte) string {
	for line := range bytes.SplitSeq(text, []byte("\n")) {
		rest := bytes.TrimLeft(line, " \t")
		if len(rest) < len(line) && len(rest) > 0 && rest[0] == '"' {
			return string(line[:len(line)-len(rest)])
		}
	}

	return "  "
}

// scanValue reads the value that starts at or after a position and returns
// where it ends. The text is valid JSON: OpenJSON checked it, and every
// edit keeps it so.
func scanValue(text []byte, position int) (span, int) {
	position = skipSpace(text, position)
	if position >= len(text) {
		return span{start: position, end: position}, position
	}

	switch text[position] {
	case '{', '[':
		return scanHolder(text, position)
	case '"':
		end := scanString(text, position)

		return span{kind: '"', start: position, end: end}, end
	default:
		end := position
		for end < len(text) && !strings.ContainsRune(",]}/ \t\r\n", rune(text[end])) {
			end++
		}

		return span{start: position, end: end}, end
	}
}

// scanHolder reads an object or an array.
func scanHolder(text []byte, position int) (span, int) {
	holder := span{kind: text[position], start: position}
	position++

	for {
		position = skipSpace(text, position)
		if position >= len(text) {
			break
		}

		if text[position] == '}' || text[position] == ']' {
			position++

			break
		}

		if text[position] == ',' {
			position++

			continue
		}

		entry := member{start: position}

		if holder.kind == '{' {
			end := scanString(text, position)
			// The text is valid JSON, so the key decodes.
			_ = json.Unmarshal(text[position:end], &entry.key)
			position = skipSpace(text, end) + 1
		}

		entry.value, position = scanValue(text, position)
		holder.items = append(holder.items, entry)
	}

	holder.end = position

	return holder, position
}

// scanString returns where the string that starts at a position ends.
func scanString(text []byte, position int) int {
	for position++; position < len(text); position++ {
		switch text[position] {
		case '\\':
			position++
		case '"':
			return position + 1
		}
	}

	return position
}

// skipSpace steps over white space and comments. Strict JSON has no slash
// outside of a string, so it reads both kinds of file.
func skipSpace(text []byte, position int) int {
	for position < len(text) {
		switch {
		case strings.ContainsRune(" \t\r\n", rune(text[position])):
			position++
		case bytes.HasPrefix(text[position:], []byte("//")):
			position += len(line(text[position:]))
		case bytes.HasPrefix(text[position:], []byte("/*")):
			closes := bytes.Index(text[position:], []byte("*/"))
			if closes < 0 {
				return len(text)
			}

			position += closes + len("*/")
		default:
			return position
		}
	}

	return position
}

// plain returns a relaxed document as strict JSON of the same length:
// comments and the comma after a last member become spaces.
func plain(text []byte) []byte {
	strict := bytes.Clone(text)
	comma := -1

	for position := 0; position < len(strict); {
		next := skipSpace(strict, position)
		for blank := position; blank < next; blank++ {
			if !strings.ContainsRune("\t\r\n", rune(strict[blank])) {
				strict[blank] = ' '
			}
		}

		if position = next; position >= len(strict) {
			break
		}

		switch strict[position] {
		case '"':
			comma, position = -1, scanString(strict, position)
		case ',':
			comma, position = position, position+1
		case '}', ']':
			if comma >= 0 {
				strict[comma] = ' '
			}

			comma, position = -1, position+1
		default:
			comma, position = -1, position+1
		}
	}

	return strict
}
