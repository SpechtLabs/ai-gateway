// Package ir is the representation between the API formats. A decoder turns
// a format into it, an encoder turns it into another format.
//
//	ir.go        conversations, requests and tools
//	answer.go    whole answers and the events of a stream
//	tools.go     tool names that differ between the formats
//	sequence.go  puts parts that arrive mixed into one order
//	envelope.go  reasoning of one provider inside the other's format
//	problem.go   what can't be translated, and what was left out
package ir

import (
	"strings"

	"github.com/spechtlabs/ai-gateway/pkg/translate/wire"
)

// Role is the author of a message.
type Role string

// The roles.
const (
	// RoleUser is the person or the client's program.
	RoleUser Role = "user"

	// RoleAssistant is the model.
	RoleAssistant Role = "assistant"

	// RoleSystem is the operator. OpenAI calls it `developer`.
	RoleSystem Role = "system"
)

// Kind says what a block holds.
type Kind string

// The kinds of blocks.
const (
	// KindText is text.
	KindText Kind = "text"

	// KindRefusal is the text in which a model declines.
	KindRefusal Kind = "refusal"

	// KindImage is a picture.
	KindImage Kind = "image"

	// KindDocument is a file such as a PDF.
	KindDocument Kind = "document"

	// KindCall is a tool call of the model.
	KindCall Kind = "call"

	// KindResult is the answer to a tool call.
	KindResult Kind = "result"

	// KindReasoning is reasoning that only its provider can read.
	KindReasoning Kind = "reasoning"

	// KindSearch is a web search that the provider ran.
	KindSearch Kind = "search"
)

// Message is one turn, or a part of one.
type Message struct {
	// Role is the author.
	Role Role

	// Blocks are the parts in order.
	Blocks []Block
}

// Block is a part of a message. The kind says which field is set.
type Block struct {
	// Kind says what the block holds.
	Kind Kind

	// Text belongs to text and refusals.
	Text string

	// Citations are the sources of an answer's text.
	Citations []Citation

	// Media belongs to images and documents.
	Media *Media

	// Call belongs to tool calls.
	Call *Call

	// Result belongs to tool results.
	Result *Result

	// Reasoning belongs to reasoning and searches.
	Reasoning *Reasoning
}

// Media is a file, either as data or as an address.
type Media struct {
	// Type is the media type, such as image/png. It is empty for addresses.
	Type string

	// Data is the file in base64.
	Data string

	// URL is where the provider finds the file.
	URL string

	// Name is the file name of a document.
	Name string

	// Detail is OpenAI's resolution hint for images.
	Detail string
}

// Call is a tool call.
type Call struct {
	// ID connects the call with its result.
	ID string

	// Kind is the kind of tool.
	Kind ToolKind

	// Name is the tool.
	Name ToolName

	// Input is JSON, and for custom tools free text.
	Input string

	// Plaintext tells Codex that the arguments are not encrypted, although
	// the tool asked for it.
	Plaintext bool
}

// Result is the answer to a tool call.
type Result struct {
	// CallID is the ID of the call.
	CallID string

	// Kind is the kind of tool.
	Kind ToolKind

	// Failed is set when the tool reported an error.
	Failed bool

	// Blocks are text, images and documents.
	Blocks []Block
}

// Reasoning carries what one provider wants back unchanged.
type Reasoning struct {
	// Claude is one or more content blocks of the Messages format, as they
	// were received.
	Claude string

	// OpenAI is an item of the Responses format, as it was received.
	OpenAI string

	// Chat is the field that the reasoning had in Chat Completions. The
	// whole reasoning is in the summary then. It is set from the start of a
	// stream.
	Chat string

	// Summary is readable text, if the provider gave any.
	Summary []string

	// Query is what a web search looked for.
	Query string
}

// Citation is a web page that an answer refers to.
type Citation struct {
	// URL is the address of the page.
	URL string

	// Title is the title of the page.
	Title string
}

// ToolKind is the kind of a tool.
type ToolKind string

// The kinds of tools.
const (
	// ToolFunction takes JSON.
	ToolFunction ToolKind = "function"

	// ToolCustom takes free text, such as a patch.
	ToolCustom ToolKind = "custom"

	// ToolLocalShell is the shell that OpenAI models know without a schema.
	ToolLocalShell ToolKind = "local_shell"

	// ToolSearch is the tool with which a model asks the client for more
	// tools. The client runs the search, and what it finds are tools of the
	// conversation from then on.
	ToolSearch ToolKind = "tool_search"

	// ToolWebSearch runs at the provider.
	ToolWebSearch ToolKind = "web_search"
)

// Tool is a tool the model may call.
type Tool struct {
	// Kind is the kind of tool.
	Kind ToolKind

	// Name is the tool.
	Name ToolName

	// Description tells the model what the tool does.
	Description string

	// Schema is the JSON schema of the input.
	Schema string

	// Strict makes the provider enforce the schema.
	Strict bool

	// Syntax is the notation of the grammar of a custom tool.
	Syntax string

	// Grammar limits the input of a custom tool.
	Grammar string

	// Domains is a JSON list of the only sites a web search may use.
	Domains string

	// Location is a JSON object with the place a web search is made for.
	Location string

	// Plaintext is set when the client asked for encrypted arguments.
	Plaintext bool
}

// ChoiceMode says whether the model has to call a tool.
type ChoiceMode string

// The modes. The zero value leaves it to the provider.
const (
	// ChoiceAuto lets the model decide.
	ChoiceAuto ChoiceMode = "auto"

	// ChoiceNone forbids calls.
	ChoiceNone ChoiceMode = "none"

	// ChoiceRequired demands a call of any tool.
	ChoiceRequired ChoiceMode = "required"

	// ChoiceTool demands a call of the named tool.
	ChoiceTool ChoiceMode = "tool"
)

// Choice limits which tools the model calls.
type Choice struct {
	// Mode says whether the model has to call a tool.
	Mode ChoiceMode

	// Name is the demanded tool.
	Name ToolName

	// Kind is the kind of the demanded tool.
	Kind ToolKind

	// Single forbids more than one call at a time.
	Single bool
}

// FormatKind is the shape of a structured answer.
type FormatKind string

// The shapes. The zero value is plain text.
const (
	// FormatObject is any JSON object.
	FormatObject FormatKind = "json_object"

	// FormatSchema is JSON that follows a schema.
	FormatSchema FormatKind = "json_schema"
)

// Format is the demanded shape of the answer.
type Format struct {
	// Kind is the shape.
	Kind FormatKind

	// Name is OpenAI's label of the schema.
	Name string

	// Schema is the JSON schema.
	Schema string

	// Strict makes the provider enforce the schema.
	Strict bool
}

// Request is a request to a model.
type Request struct {
	// Model is the model the client asked for.
	Model string

	// Stream is set when the client wants server-sent events.
	Stream bool

	// StreamUsage is set when a Chat Completions client wants the usage at
	// the end of a stream.
	StreamUsage bool

	// System are the instructions before the conversation.
	System []string

	// Messages is the conversation.
	Messages []Message

	// Tools are the tools the model may call.
	Tools []Tool

	// Choice limits which tools the model calls.
	Choice Choice

	// Format is the shape of the answer.
	Format Format

	// MaxOutput is the most tokens of the answer, and 0 without a limit.
	MaxOutput int64

	// Temperature is a JSON number. It is empty for the default.
	Temperature string

	// TopP is a JSON number. It is empty for the default.
	TopP string

	// Stop are texts that end the answer.
	Stop []string

	// Effort is how much the model should think. It is empty for the default.
	Effort Effort

	// Summary is set when the client wants to read a summary of the reasoning.
	Summary bool

	// Verbosity is OpenAI's hint for the length of the answer.
	Verbosity string

	// CacheKey keeps a conversation on machines that have it cached.
	CacheKey string

	// Report collects what was left out.
	Report *Report

	// Paths are the client's names for what an encoder may have to leave out.
	Paths Paths
}

// Paths name fields in the client's format, for the report.
type Paths struct {
	// Effort is the field with the reasoning effort.
	Effort string

	// Summary is the field that asks for a reasoning summary.
	Summary string

	// Verbosity is the field with the length of the answer.
	Verbosity string

	// Reasoning is where the conversation holds encrypted reasoning.
	Reasoning string

	// Search is where the conversation holds searches of the provider.
	Search string

	// Detail is the resolution hint of an image.
	Detail string

	// CacheKey is the field that names the conversation for the cache.
	CacheKey string
}

// Effort is how much a model should think.
type Effort string

// The levels from little to much.
const (
	// EffortNone turns reasoning off.
	EffortNone Effort = "none"

	// EffortMinimal is OpenAI's level below low.
	EffortMinimal Effort = "minimal"

	// EffortLow is for simple tasks.
	EffortLow Effort = "low"

	// EffortMedium is between low and high.
	EffortMedium Effort = "medium"

	// EffortHigh is for hard tasks.
	EffortHigh Effort = "high"

	// EffortXHigh is above high.
	EffortXHigh Effort = "xhigh"

	// EffortMax has no limit.
	EffortMax Effort = "max"
)

// Size is about how many bytes the conversation has. Encoders use it to
// allocate their buffer once.
func (request *Request) Size() int {
	size := 0
	for _, text := range request.System {
		size += len(text)
	}

	for _, tool := range request.Tools {
		size += len(tool.Description) + len(tool.Schema) + len(tool.Grammar)
	}

	for _, message := range request.Messages {
		size += sizeOf(message.Blocks)
	}

	// Escapes and field names take more room.
	return size + size/8
}

func sizeOf(blocks []Block) int {
	const perBlock = 64

	size := 0

	for _, block := range blocks {
		size += len(block.Text) + perBlock

		switch {
		case block.Media != nil:
			size += len(block.Media.Data)
		case block.Call != nil:
			size += len(block.Call.Input)
		case block.Result != nil:
			size += sizeOf(block.Result.Blocks)
		case block.Reasoning != nil:
			size += len(block.Reasoning.Claude) + len(block.Reasoning.OpenAI)
			if block.Reasoning.Chat != "" {
				size += len(strings.Join(block.Reasoning.Summary, ""))
			}
		}
	}

	return size
}

// MediaFromURL reads a data URL, or keeps another address as it is.
func MediaFromURL(address string) *Media {
	rest, isData := strings.CutPrefix(address, "data:")
	if !isData {
		return &Media{URL: address}
	}

	header, data, _ := strings.Cut(rest, ",")
	mediaType, _, _ := strings.Cut(header, ";")

	return &Media{Type: mediaType, Data: data}
}

// Address returns the URL, or the file as a data URL.
func (media *Media) Address() string {
	if media.URL != "" {
		return media.URL
	}

	return wire.DataURL(media.Type, media.Data)
}

// FileName returns the name of a document. OpenAI requires one.
func (media *Media) FileName() string {
	if media.Name != "" {
		return media.Name
	}

	return "document.pdf"
}

// Label returns the name of the schema. OpenAI requires one.
func (format Format) Label() string {
	if format.Name != "" {
		return format.Name
	}

	return "response"
}

// Marked returns the blocks of a result, with a note if the tool failed.
// OpenAI has no field for that.
func (result *Result) Marked() []Block {
	if !result.Failed {
		return result.Blocks
	}

	return append([]Block{{Kind: KindText, Text: "The tool call failed."}}, result.Blocks...)
}

// Text returns a result that consists of text only.
func (result *Result) Text() (string, bool) {
	texts := make([]string, 0, len(result.Blocks)+1)

	for _, block := range result.Marked() {
		if block.Kind != KindText {
			return "", false
		}

		texts = append(texts, block.Text)
	}

	return strings.Join(texts, "\n"), true
}
