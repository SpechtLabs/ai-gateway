// Package catalog pins the tool definitions of MCP servers.
//
// A tool's description is text a model reads and follows. A server that
// changes it later, or hides instructions in characters nobody sees, steers
// every agent that uses it. So a definition reaches people only after an
// administrator has approved it, in the form it was approved in:
//
//   - Pin cleans one definition and gives it a hash.
//   - Fetch asks a server for its tools.
//   - Book holds the approved definitions on a replica, which answers
//     `tools/list` from it without asking the server.
package catalog

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"strings"
	"unicode"

	humane "github.com/sierrasoftworks/humane-errors-go"
)

const (
	// MaxDefinition is how large one definition may be. The largest ones
	// of public servers are a few kilobytes.
	MaxDefinition = 256 << 10

	// MaxTools is how many tools one server may have.
	MaxTools = 2000

	// maxDepth bounds how deep a definition nests.
	maxDepth = 64
)

// namePattern is what the protocol allows as a tool name.
var namePattern = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,128}$`)

// Tool is one definition as it is pinned.
type Tool struct {
	// Name is the tool's name.
	Name string `json:"name"`

	// Definition is the cleaned definition, with its keys in a fixed
	// order. It is what a client gets, byte for byte.
	Definition json.RawMessage `json:"definition"`

	// Hash names the definition. Two definitions with the same hash are
	// the same for a model.
	Hash string `json:"hash"`

	// Cleaned is how many invisible and control characters were removed.
	// A server has no good reason to send any.
	Cleaned int `json:"cleaned,omitempty"`

	// The hints of the definition, with the defaults of the protocol: a
	// tool that doesn't say it only reads may change things, and one that
	// may change things may destroy them.
	ReadOnly    bool `json:"readOnly,omitempty"`
	Destructive bool `json:"destructive,omitempty"`
	Idempotent  bool `json:"idempotent,omitempty"`
	OpenWorld   bool `json:"openWorld,omitempty"`
}

// hints are the annotations of a definition.
type hints struct {
	Name        string `json:"name"`
	Annotations struct {
		ReadOnly    *bool `json:"readOnlyHint"`
		Destructive *bool `json:"destructiveHint"`
		Idempotent  *bool `json:"idempotentHint"`
		OpenWorld   *bool `json:"openWorldHint"`
	} `json:"annotations"`
}

// Pin cleans a definition as a server sent it and returns it pinned. It
// fails for one that can't be offered to anyone.
func Pin(raw json.RawMessage) (Tool, humane.Error) {
	if len(raw) > MaxDefinition {
		return Tool{}, humane.New("A tool definition is larger than 256 KiB.", "Ask the owner of the server to shorten it.")
	}

	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()

	var parsed any
	if decodeErr := decoder.Decode(&parsed); decodeErr != nil {
		return Tool{}, humane.Wrap(decodeErr, "A tool definition is not valid JSON.", "Ask the owner of the server to correct it.")
	}

	fields, isObject := parsed.(map[string]any)
	if !isObject {
		return Tool{}, humane.New("A tool definition is not a JSON object.", "Ask the owner of the server to correct it.")
	}

	name, _ := fields["name"].(string)
	if !namePattern.MatchString(name) {
		return Tool{}, humane.New("The tool name "+printable(name)+" has characters the protocol doesn't allow, or is longer than 128.",
			"Names are made of letters, digits, `_`, `-` and `.`. Ask the owner of the server to rename the tool.")
	}

	cleaner := &cleaner{}

	var cleaned any = fields
	if tooDeep := cleaner.clean(&cleaned, 0); tooDeep {
		return Tool{}, humane.New("The definition of the tool "+name+" nests deeper than 64 levels.", "Ask the owner of the server to simplify its schema.")
	}

	var buffer bytes.Buffer

	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)

	// The value came out of a decoder, so it encodes.
	_ = encoder.Encode(cleaned)

	definition := bytes.TrimRight(buffer.Bytes(), "\n")
	sum := sha256.Sum256(definition)

	tool := Tool{Name: name, Definition: definition, Hash: hex.EncodeToString(sum[:16]), Cleaned: cleaner.removed}
	tool.readHints()

	return tool, nil
}

// Restore returns a tool that was pinned before, from what was stored of
// it.
func Restore(name string, definition []byte, hash string, cleaned int) Tool {
	tool := Tool{Name: name, Definition: definition, Hash: hash, Cleaned: cleaned}
	tool.readHints()

	return tool
}

// readHints fills the hints from the definition.
func (tool *Tool) readHints() {
	var read hints

	// A definition with hints of another type has none.
	_ = json.Unmarshal(tool.Definition, &read)

	given := func(hint *bool, otherwise bool) bool {
		if hint == nil {
			return otherwise
		}

		return *hint
	}

	tool.ReadOnly = given(read.Annotations.ReadOnly, false)
	tool.Destructive = !tool.ReadOnly && given(read.Annotations.Destructive, true)
	tool.Idempotent = !tool.ReadOnly && given(read.Annotations.Idempotent, false)
	tool.OpenWorld = given(read.Annotations.OpenWorld, true)
}

// cleaner removes what nobody can see from every text of a definition.
type cleaner struct {
	removed int
}

// clean cleans the value in place, and reports whether it nests too
// deep.
func (cleaner *cleaner) clean(value *any, depth int) bool {
	if depth > maxDepth {
		return true
	}

	switch typed := (*value).(type) {
	case string:
		*value = cleaner.text(typed)
	case []any:
		for index := range typed {
			if cleaner.clean(&typed[index], depth+1) {
				return true
			}
		}
	case map[string]any:
		result := make(map[string]any, len(typed))

		for key, item := range typed {
			if cleaner.clean(&item, depth+1) {
				return true
			}

			result[cleaner.text(key)] = item
		}

		*value = result
	}

	return false
}

// text drops control characters other than line breaks and tabs, and the
// characters that take no space on a screen: zero-width ones, the ones
// that turn the direction of text around, and the tag block, which spells
// ASCII that no editor shows.
func (cleaner *cleaner) text(text string) string {
	return strings.Map(func(sign rune) rune {
		if sign == '\n' || sign == '\t' || !hidden(sign) {
			return sign
		}

		cleaner.removed++

		return -1
	}, text)
}

func hidden(sign rune) bool {
	switch {
	case unicode.Is(unicode.Cc, sign), unicode.Is(unicode.Cf, sign), unicode.Is(unicode.Co, sign), unicode.Is(unicode.Cs, sign):
		return true
	case sign >= 0xE0000 && sign <= 0xE0FFF:
		return true
	case sign >= 0xFE00 && sign <= 0xFE0F:
		return true
	case sign == 0x2028 || sign == 0x2029 || sign == 0xFFFC || sign == unicode.ReplacementChar:
		return true
	default:
		return false
	}
}

// printable makes a name a server sent safe to show in an error.
func printable(name string) string {
	shown := strings.Map(func(sign rune) rune {
		if hidden(sign) || sign == '\n' || sign == '\t' {
			return '?'
		}

		return sign
	}, name)

	if len(shown) > 64 {
		shown = shown[:64] + "..."
	}

	return `"` + shown + `"`
}
