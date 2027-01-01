package content

import (
	"encoding/json"
	"slices"
	"strings"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/spechtlabs/ai-gateway/pkg/translate/ir"
)

// The attributes of the OpenTelemetry conventions for generative AI. Each
// holds JSON in the structure the conventions prescribe, so that a backend
// which knows them can show a conversation. They say the same as
// AttributeInput and AttributeOutput, which hold the bodies as they were.
const (
	// AttributeInputMessages holds the conversation the client sent.
	AttributeInputMessages = attribute.Key("gen_ai.input.messages")

	// AttributeOutputMessages holds the answer the client received.
	AttributeOutputMessages = attribute.Key("gen_ai.output.messages")

	// AttributeSystemInstructions holds the instructions before the
	// conversation.
	AttributeSystemInstructions = attribute.Key("gen_ai.system_instructions")

	// AttributeResponseID holds the provider's ID of the answer.
	AttributeResponseID = attribute.Key("gen_ai.response.id")

	// AttributeFinishReasons holds why the model stopped.
	AttributeFinishReasons = attribute.Key("gen_ai.response.finish_reasons")
)

// The roles and the types of parts the conventions name.
const (
	roleTool = "tool"

	partText         = "text"
	partReasoning    = "reasoning"
	partCall         = "tool_call"
	partResult       = "tool_call_response"
	partServerCall   = "server_tool_call"
	partBlob         = "blob"
	partURI          = "uri"
	modalityImage    = "image"
	modalityDocument = "document"
	webSearch        = "web_search"
)

// attempts bounds how often a value is cut again until it fits. Each one
// halves what the texts may take.
const attempts = 24

// message is one message of the conventions.
type message struct {
	Role         string `json:"role"`
	Parts        []part `json:"parts"`
	FinishReason string `json:"finish_reason,omitempty"`
}

// part is one part of a message. The type says which fields are set.
type part struct {
	Type      string          `json:"type"`
	Content   string          `json:"content,omitempty"`
	ID        string          `json:"id,omitempty"`
	Name      string          `json:"name,omitempty"`
	Arguments json.RawMessage `json:"arguments,omitempty"`
	Response  *string         `json:"response,omitempty"`
	Modality  string          `json:"modality,omitempty"`
	MimeType  string          `json:"mime_type,omitempty"`
	URI       string          `json:"uri,omitempty"`
	Search    *serverCall     `json:"server_tool_call,omitempty"`

	// input is what a tool was called with: JSON, or free text for tools
	// without a schema. It becomes Arguments when the part is written.
	input string
}

// serverCall is a tool the provider ran itself.
type serverCall struct {
	Type  string `json:"type"`
	Query string `json:"query,omitempty"`
}

// texts returns every text of a part that a person or a model wrote.
func (piece *part) texts() []*string {
	found := []*string{&piece.Content, &piece.input, &piece.URI}
	if piece.Response != nil {
		found = append(found, piece.Response)
	}

	if piece.Search != nil {
		found = append(found, &piece.Search.Query)
	}

	return found
}

// Conversation records the conversation of a request in the structure of
// the GenAI conventions. It calls read only if the result will be recorded,
// and records nothing when read returns nil. A conversation above the limit
// loses its oldest messages first, and one message with the cut mark stands
// in their place.
func (recorder *Recorder) Conversation(span trace.Span, person Person, read func() *ir.Request) {
	if recorder == nil || span == nil || !span.IsRecording() {
		return
	}

	request := read()
	if request == nil {
		return
	}

	system := make([]part, 0, len(request.System))
	for _, text := range request.System {
		system = append(system, part{Type: partText, Content: text})
	}

	messages := make([]message, 0, len(request.Messages))
	for _, turn := range request.Messages {
		messages = append(messages, split(string(turn.Role), turn.Blocks)...)
	}

	// The newest texts are redacted first, because they use up what may be
	// recorded and are the ones that stay.
	redactor := recorder.redactor(person)
	for _, turn := range slices.Backward(messages) {
		redact(redactor, turn.Parts)
	}

	recorder.set(span, AttributeInputMessages, fitMessages(messages, recorder.limit, true))

	redact(recorder.redactor(person), system)
	recorder.set(span, AttributeSystemInstructions, fitParts(system, recorder.limit))
}

// Answer records an answer in the structure of the GenAI conventions, with
// its ID and the reason the model stopped for. It calls read only if the
// result will be recorded, and records nothing when read returns nil.
func (recorder *Recorder) Answer(span trace.Span, person Person, read func() *ir.Answer) {
	if recorder == nil || span == nil || !span.IsRecording() {
		return
	}

	answer := read()
	if answer == nil {
		return
	}

	if answer.ID != "" {
		span.SetAttributes(AttributeResponseID.String(answer.ID))
	}

	reason := finishReason(answer.Ending.Stop)
	if reason != "" {
		span.SetAttributes(AttributeFinishReasons.StringSlice([]string{reason}))
	}

	parts := render(answer.Blocks)
	if len(parts) == 0 {
		return
	}

	redact(recorder.redactor(person), parts)
	recorder.set(span, AttributeOutputMessages, fitMessages([]message{{Role: string(ir.RoleAssistant), Parts: parts, FinishReason: reason}}, recorder.limit, false))
}

// redactor returns what removes secrets and personal data, or nil in the
// mode that records everything.
func (recorder *Recorder) redactor(person Person) *redactor {
	if recorder.full {
		return nil
	}

	return newRedactor(recorder.scanner, person, recorder.limit)
}

func (recorder *Recorder) set(span trace.Span, key attribute.Key, value []byte) {
	if len(value) != 0 {
		span.SetAttributes(key.String(string(value)))
	}
}

// redact cleans every text of the parts. Without a redactor they stay.
func redact(redactor *redactor, parts []part) {
	if redactor == nil {
		return
	}

	for index := range parts {
		for _, text := range parts[index].texts() {
			*text = redactor.text(*text)
		}
	}
}

// finishReason returns the conventions' word for the end of an answer. An
// answer that broke off has none.
func finishReason(stop ir.Stop) string {
	switch stop {
	case ir.StopEnd, ir.StopSequence, ir.StopPause:
		return "stop"
	case ir.StopTool:
		return "tool_call"
	case ir.StopLimit, ir.StopContext:
		return "length"
	case ir.StopRefusal:
		return "content_filter"
	}

	return ""
}

// split returns a turn as messages. The results of tools are messages of
// the role `tool` in the conventions, and everything else keeps its role.
func split(role string, blocks []ir.Block) []message {
	var messages []message

	for _, piece := range render(blocks) {
		author := role
		if piece.Type == partResult {
			author = roleTool
		}

		if last := len(messages) - 1; last >= 0 && messages[last].Role == author {
			messages[last].Parts = append(messages[last].Parts, piece)

			continue
		}

		messages = append(messages, message{Role: author, Parts: []part{piece}})
	}

	return messages
}

// render returns the parts of blocks. A file is named by its kind and type
// without its bytes, and reasoning only where the provider gave readable
// text: what is sealed for one provider is no content anyone can read.
func render(blocks []ir.Block) []part {
	parts := make([]part, 0, len(blocks))

	for _, block := range blocks {
		if piece, said := rendered(block); said {
			parts = append(parts, piece)
		}
	}

	return parts
}

// rendered returns the part of one block, and false for a block that says
// nothing a person could read.
func rendered(block ir.Block) (part, bool) {
	switch block.Kind {
	case ir.KindText, ir.KindRefusal:
		return part{Type: partText, Content: block.Text}, block.Text != ""
	case ir.KindImage:
		return file(modalityImage, block.Media), true
	case ir.KindDocument:
		return file(modalityDocument, block.Media), true
	case ir.KindCall:
		if block.Call != nil {
			return part{Type: partCall, ID: block.Call.ID, Name: toolName(block.Call.Name), input: block.Call.Input}, true
		}
	case ir.KindResult:
		if block.Result != nil {
			return result(block.Result), true
		}
	case ir.KindReasoning:
		if block.Reasoning != nil && len(block.Reasoning.Summary) != 0 {
			return part{Type: partReasoning, Content: strings.Join(block.Reasoning.Summary, "\n")}, true
		}
	case ir.KindSearch:
		if block.Reasoning != nil {
			return part{Type: partServerCall, Name: webSearch, Search: &serverCall{Type: webSearch, Query: block.Reasoning.Query}}, true
		}
	}

	return part{}, false
}

// toolName returns a tool's name, with its namespace in front where the
// client gave one.
func toolName(name ir.ToolName) string {
	if name.Namespace == "" {
		return name.Name
	}

	return name.Namespace + "." + name.Name
}

func file(modality string, media *ir.Media) part {
	if media == nil {
		return part{Type: partBlob, Modality: modality}
	}

	if media.URL != "" && !strings.HasPrefix(media.URL, "data:") {
		return part{Type: partURI, Modality: modality, MimeType: media.Type, URI: media.URL}
	}

	return part{Type: partBlob, Modality: modality, MimeType: media.Type}
}

func result(found *ir.Result) part {
	texts := make([]string, 0, len(found.Blocks))

	for _, block := range found.Blocks {
		switch block.Kind {
		case ir.KindText, ir.KindRefusal:
			texts = append(texts, block.Text)
		case ir.KindImage:
			texts = append(texts, "["+modalityImage+"]")
		case ir.KindDocument:
			texts = append(texts, "["+modalityDocument+"]")
		case ir.KindCall, ir.KindResult, ir.KindReasoning, ir.KindSearch:
		}
	}

	response := strings.Join(texts, "\n")

	return part{Type: partResult, ID: found.CallID, Response: &response}
}

// fitMessages returns the messages as JSON of at most limit bytes, or nil
// if nothing of them fits. With newest, the oldest messages go first and one
// message with the cut mark stands in their place. After that, texts are
// cut until the rest fits.
func fitMessages(messages []message, limit int, newest bool) []byte {
	if len(messages) == 0 {
		return nil
	}

	if newest {
		messages = latest(messages, limit)
	}

	var texts []*string

	// From the newest part to the oldest, so that the oldest are cut first.
	for _, turn := range slices.Backward(messages) {
		for place := range slices.Backward(turn.Parts) {
			texts = append(texts, turn.Parts[place].texts()...)
		}
	}

	return fit(texts, limit, func() []byte {
		for index := range messages {
			arguments(messages[index].Parts)
		}

		return marshal(messages)
	})
}

// fitParts returns the parts as JSON of at most limit bytes, or nil if
// there are none or nothing of them fits. The first texts stay.
func fitParts(parts []part, limit int) []byte {
	if len(parts) == 0 {
		return nil
	}

	var texts []*string
	for index := range parts {
		texts = append(texts, parts[index].texts()...)
	}

	return fit(texts, limit, func() []byte {
		arguments(parts)

		return marshal(parts)
	})
}

// latest returns the newest messages that fit into the limit together, and
// in front of them a message with the cut mark if older ones were left out.
// The newest message always stays, whatever its length.
func latest(messages []message, limit int) []message {
	marker := message{Parts: []part{{Type: partText, Content: cutMark}}}
	room := limit - len(marshal([]message{marker})) - len(roleTool)

	first := len(messages) - 1

	for index, turn := range slices.Backward(messages) {
		arguments(turn.Parts)

		// One more for the comma between two messages.
		room -= len(marshal(turn)) + 1
		if room < 0 {
			break
		}

		first = index
	}

	if first == 0 {
		return messages
	}

	marker.Role = messages[first-1].Role

	return append([]message{marker}, messages[first:]...)
}

// fit returns what encode writes, with the texts cut until it has at most
// limit bytes. The texts come in the order in which they may use the room:
// the first ones stay whole, the one that crosses the limit ends with the
// cut mark, and each later one is only the mark. It returns nil if even
// that is too long.
func fit(texts []*string, limit int, encode func() []byte) []byte {
	encoded := encode()
	if len(encoded) <= limit {
		return encoded
	}

	whole := make([]string, len(texts))
	for index, text := range texts {
		whole[index] = *text
	}

	room := limit

	for range attempts {
		left := room

		for index, text := range texts {
			switch {
			case whole[index] == "":
			case len(whole[index]) <= left:
				*text = whole[index]
				left -= len(whole[index])
			case left > len(cutMark):
				*text = cut(whole[index], left)
				left = 0
			default:
				*text = cutMark
			}
		}

		if encoded = encode(); len(encoded) <= limit {
			return encoded
		}

		room /= 2
	}

	return nil
}

// arguments writes what each tool was called with: as JSON where it is
// JSON, and as a text where it is free text or was cut.
func arguments(parts []part) {
	for index := range parts {
		piece := &parts[index]

		switch {
		case piece.input == "":
			piece.Arguments = nil
		case json.Valid([]byte(piece.input)):
			piece.Arguments = json.RawMessage(piece.input)
		default:
			piece.Arguments = marshal(piece.input)
		}
	}
}

// marshal encodes a value that can always be encoded.
func marshal(value any) []byte {
	encoded, encodeErr := json.Marshal(value)
	if encodeErr != nil {
		return nil
	}

	return encoded
}
