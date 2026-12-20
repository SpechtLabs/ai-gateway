package ir

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/spechtlabs/ai-gateway/pkg/protocol/scan"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/translate/wire"
)

// CustomField is the one parameter of a function that stands in for a tool
// with free text input.
const CustomField = "input"

// defaultNamespace is the one Codex gives to tools without a namespace.
const defaultNamespace = "functions"

// hashLength is how much of a hash goes into a shortened name.
const hashLength = 8

// ToolName is a name with the namespace that only Responses has.
type ToolName struct {
	// Namespace groups tools. It is empty for most.
	Namespace string `json:"namespace,omitempty"`

	// Name is the name within the namespace.
	Name string `json:"name"`
}

// Flat returns the name for a format without namespaces. It depends on the
// name alone, so that it is the same on every turn, whatever other tools the
// request has.
func (name ToolName) Flat(limit int) string {
	full := name.Name
	if name.Namespace != "" && name.Namespace != defaultNamespace {
		full = strings.TrimRight(name.Namespace, "_") + "__" + name.Name
	}

	return safeName(full, limit)
}

// CallID returns an ID that every format accepts. Claude allows only letters,
// digits, _ and -, and OpenAI allows 64 characters.
func CallID(id string) string {
	const limit = 64

	return safeName(id, limit)
}

func safeName(name string, limit int) string {
	valid := []byte(name)
	for index, char := range valid {
		if !isNameChar(char) {
			valid[index] = '_'
		}
	}

	if string(valid) == name && len(name) <= limit && name != "" {
		return name
	}

	sum := sha256.Sum256([]byte(name))
	valid = valid[:min(len(valid), limit-hashLength-1)]

	return string(valid) + "_" + hex.EncodeToString(sum[:])[:hashLength]
}

func isNameChar(char byte) bool {
	return char == '_' || char == '-' || (char >= '0' && char <= '9') || (char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z')
}

// Origin is the client's tool behind a name that a provider uses.
type Origin struct {
	// Kind is the kind of tool the client declared.
	Kind ToolKind

	// Name is the client's name for it.
	Name ToolName

	// Plaintext is set when the client asked for encrypted arguments.
	Plaintext bool
}

// Origins finds the client's tools by the name the provider uses. It holds
// only those that differ.
type Origins map[string]Origin

// Flatten gives every tool the name that the provider sees.
func Flatten(tools []Tool, limit int) (Origins, humane.Error) {
	origins := Origins{}
	taken := map[string]bool{}

	for _, tool := range tools {
		flat := tool.Name.Flat(limit)
		if taken[flat] {
			return nil, humane.New(fmt.Sprintf("Two tools are called %q once their namespace is part of the name.", flat),
				"Rename one of the tools.")
		}

		taken[flat] = true

		if tool.Kind != ToolFunction || flat != tool.Name.Name || tool.Name.Namespace != "" || tool.Plaintext {
			origins[flat] = Origin{Kind: tool.Kind, Name: tool.Name, Plaintext: tool.Plaintext}
		}
	}

	return origins, nil
}

// Call returns the client's tool for a provider's name.
func (origins Origins) Call(id, name string) Call {
	origin, differs := origins[name]
	if !differs {
		origin = Origin{Kind: ToolFunction, Name: ToolName{Name: name}}
	}

	return Call{ID: CallID(id), Kind: origin.Kind, Name: origin.Name, Plaintext: origin.Plaintext}
}

// CallReader turns the input of a provider's function call into the input of
// the client's tool, while it arrives.
type CallReader struct {
	call   Call
	raw    strings.Builder
	custom *wire.Partial
}

// NewCallReader returns a reader for one call.
func NewCallReader(call Call) *CallReader {
	reader := &CallReader{call: call}
	if call.Kind == ToolCustom {
		reader.custom = wire.NewPartial(CustomField)
	}

	return reader
}

// Write takes the next piece of JSON and returns the next piece of input.
func (reader *CallReader) Write(piece string) string {
	if reader.custom != nil {
		return reader.custom.Write(piece)
	}

	reader.raw.WriteString(piece)

	return piece
}

// Finish returns the last piece of input, and the call with all of it.
func (reader *CallReader) Finish() (string, Call) {
	call, rest := reader.call, ""

	if reader.custom != nil {
		rest, call.Input = reader.custom.Finish()

		return rest, call
	}

	call.Input = reader.raw.String()
	if strings.TrimSpace(call.Input) == "" {
		// A tool without parameters. Clients parse the input as JSON.
		rest, call.Input = "{}", "{}"
	}

	return rest, call
}

// FunctionInput returns a call's input as the JSON object that a function
// needs.
func FunctionInput(call Call) string {
	if call.Kind == ToolCustom {
		return field(CustomField, call.Input)
	}

	if strings.TrimSpace(call.Input) == "" {
		return "{}"
	}

	if !scan.Valid([]byte(call.Input)) || !gjson.Parse(call.Input).IsObject() {
		// A model once wrote broken arguments. Claude refuses a history with
		// anything but an object, which would block the conversation for good.
		return field("invalid_arguments", call.Input)
	}

	return call.Input
}

func field(name, value string) string {
	writer := wire.NewWriter(len(name) + len(value) + 8)
	writer.Object()
	writer.Text(name, value)
	writer.EndObject()

	return string(writer.Bytes())
}

// FunctionTool describes a custom tool or the local shell as a function.
func FunctionTool(tool Tool) Tool {
	switch tool.Kind {
	case ToolCustom:
		tool.Schema = `{"type":"object","properties":{"input":{"type":"string","description":"The complete input of the tool as plain text."}},"required":["input"],"additionalProperties":false}`
		if tool.Grammar != "" {
			tool.Description += "\n\nThe value of `input` must follow this " + tool.Syntax + " grammar:\n" + tool.Grammar
		}
	case ToolLocalShell:
		tool.Description = "Runs a command in a shell on the user's computer and returns its output."
		tool.Schema = `{"type":"object","properties":{"command":{"type":"array","items":{"type":"string"},"description":"The program and its arguments."},"timeout_ms":{"type":"integer","description":"The time limit in milliseconds."},"working_directory":{"type":"string","description":"The directory to run in."},"env":{"type":"object","additionalProperties":{"type":"string"},"description":"Additional environment variables."}},"required":["command"]}`
	case ToolSearch:
		if tool.Description == "" {
			tool.Description = "Searches for more tools by what they do. The tools it finds can be called afterwards."
		}

		if !gjson.Parse(tool.Schema).IsObject() {
			tool.Schema = `{"type":"object","properties":{"query":{"type":"string","description":"What the tool should do."}},"required":["query"]}`
		}
	case ToolFunction, ToolWebSearch:
	}

	return tool
}
