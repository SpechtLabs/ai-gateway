// Package rpc holds the messages of the Model Context Protocol as they
// travel: JSON-RPC 2.0 with the protocol's own methods, headers and error
// codes.
package rpc

import (
	"bytes"
	"encoding/json"
	"maps"
	"slices"
)

// Revisions of the protocol. The date is the last day something
// incompatible changed.
// https://modelcontextprotocol.io/specification/2026-07-28/basic/versioning
const (
	// Stateless is the revision without a handshake and without sessions.
	// Every request carries its version and the client's capabilities.
	Stateless = "2026-07-28"

	// Latest is the newest revision that opens with `initialize`.
	Latest = "2025-11-25"

	// Oldest is what a request without a version header means, and the
	// oldest revision with Streamable HTTP.
	Oldest = "2025-03-26"
)

// Version is the version of JSON-RPC every message names.
const Version = "2.0"

// The methods the gateway treats by name.
const (
	MethodDiscover      = "server/discover"
	MethodInitialize    = "initialize"
	MethodInitialized   = "notifications/initialized"
	MethodCancelled     = "notifications/cancelled" //nolint:misspell // the protocol spells it this way
	MethodPing          = "ping"
	MethodListen        = "subscriptions/listen"
	MethodToolsList     = "tools/list"
	MethodToolsCall     = "tools/call"
	MethodResourcesList = "resources/list"
	MethodTemplatesList = "resources/templates/list"
	MethodResourcesRead = "resources/read"
	MethodPromptsList   = "prompts/list"
	MethodPromptsGet    = "prompts/get"
)

// The headers of the protocol.
// https://modelcontextprotocol.io/specification/2026-07-28/basic/transports/streamable-http
const (
	HeaderVersion = "Mcp-Protocol-Version"
	HeaderSession = "Mcp-Session-Id"
	HeaderMethod  = "Mcp-Method"
	HeaderName    = "Mcp-Name"

	// HeaderParam starts the headers that repeat single arguments of a
	// tool call, for proxies that route by them.
	HeaderParam = "Mcp-Param-"
)

// The keys of `_meta` that carry what the handshake used to.
const (
	MetaVersion      = "io.modelcontextprotocol/protocolVersion"
	MetaClientInfo   = "io.modelcontextprotocol/clientInfo"
	MetaCapabilities = "io.modelcontextprotocol/clientCapabilities"
	MetaServerInfo   = "io.modelcontextprotocol/serverInfo"
)

// Error codes. The first four are JSON-RPC's, the others the protocol's.
const (
	CodeParse          = -32700
	CodeInvalidRequest = -32600
	CodeNoMethod       = -32601
	CodeInvalidParams  = -32602
	CodeInternal       = -32603

	// CodeHeaderMismatch is for headers that say something else than the
	// body.
	CodeHeaderMismatch = -32020

	// CodeVersion is for a revision the server doesn't speak. Its data
	// lists the ones it does.
	CodeVersion = -32022
)

// Legacy lists the revisions with a handshake, newest first.
func Legacy() []string {
	return []string{Latest, "2025-06-18", Oldest}
}

// IsLegacy reports whether the revision is one with a handshake that the
// gateway speaks.
func IsLegacy(version string) bool {
	return slices.Contains(Legacy(), version)
}

// Message is a request, a notification or a response. Which one it is
// follows from the fields that are set.
type Message struct {
	Version string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *Error          `json:"error,omitempty"`
}

// Error is the error of a response.
type Error struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

// IsRequest reports whether the message asks for an answer.
func (message *Message) IsRequest() bool {
	return message.Method != "" && hasID(message.ID)
}

// IsNotification reports whether the message is a request nobody answers.
func (message *Message) IsNotification() bool {
	return message.Method != "" && !hasID(message.ID)
}

// IsResponse reports whether the message answers a request.
func (message *Message) IsResponse() bool {
	return message.Method == "" && (message.Result != nil || message.Error != nil)
}

func hasID(id json.RawMessage) bool {
	return len(id) > 0 && !bytes.Equal(id, []byte("null"))
}

// Parse reads one message. The protocol has had no batches since
// 2025-06-18, so an array is refused like anything else that isn't an
// object.
func Parse(body []byte) (Message, bool) {
	var message Message

	if decodeErr := json.Unmarshal(body, &message); decodeErr != nil || message.Version != Version {
		return Message{}, false
	}

	return message, message.Method != "" || message.IsResponse()
}

// Result writes the response that carries a result.
func Result(id, result json.RawMessage) []byte {
	return envelope(id, "result", result)
}

// Failure writes the response that carries an error.
func Failure(id json.RawMessage, failure Error) []byte {
	// An Error holds nothing that can't be written.
	encoded, _ := json.Marshal(failure)

	return envelope(id, "error", encoded)
}

// envelope puts a value that is already JSON into a response, so that a
// result passes through with the bytes it came with.
func envelope(id json.RawMessage, field string, value json.RawMessage) []byte {
	if !hasID(id) {
		id = json.RawMessage("null")
	}

	out := make([]byte, 0, len(id)+len(value)+len(field)+32)
	out = append(out, `{"jsonrpc":"2.0","id":`...)
	out = append(out, id...)
	out = append(out, `,"`...)
	out = append(out, field...)
	out = append(out, `":`...)
	out = append(out, value...)

	return append(out, '}')
}

// SetMeta returns the params with the keys set in their `_meta`. Every
// other field keeps the bytes it had. Params that are no object are
// replaced by one, because nothing else can carry `_meta`.
func SetMeta(params json.RawMessage, keys map[string]json.RawMessage) json.RawMessage {
	fields := map[string]json.RawMessage{}
	_ = json.Unmarshal(params, &fields)

	meta := map[string]json.RawMessage{}
	_ = json.Unmarshal(fields["_meta"], &meta)

	maps.Copy(meta, keys)

	// Maps of raw messages always encode, and in the order of their keys.
	fields["_meta"], _ = json.Marshal(meta)
	encoded, _ := json.Marshal(fields)

	return encoded
}

// Meta returns one key of the `_meta` of params, or nil.
func Meta(params json.RawMessage, key string) json.RawMessage {
	var fields struct {
		Meta map[string]json.RawMessage `json:"_meta"`
	}

	_ = json.Unmarshal(params, &fields)

	return fields.Meta[key]
}

// Text returns the string a raw value holds, or "" if it holds none.
func Text(raw json.RawMessage) string {
	var text string

	_ = json.Unmarshal(raw, &text)

	return text
}

// Name returns what a request is about: the tool, the prompt or the
// resource. The modern revision repeats it in a header. Other requests
// have none.
func Name(message Message) string {
	var params struct {
		Name string `json:"name"`
		URI  string `json:"uri"`
	}

	_ = json.Unmarshal(message.Params, &params)

	switch message.Method {
	case MethodToolsCall, MethodPromptsGet:
		return params.Name
	case MethodResourcesRead:
		return params.URI
	default:
		return ""
	}
}

// Last returns the response in an answer that is either one JSON message
// or a stream of events, in which notifications can come first.
func Last(content []byte) Message {
	if message, isMessage := Parse(bytes.TrimSpace(content)); isMessage {
		return message
	}

	var last Message

	for line := range bytes.SplitSeq(content, []byte("\n")) {
		data, isData := bytes.CutPrefix(bytes.TrimRight(line, "\r"), []byte("data:"))
		if !isData {
			continue
		}

		if message, isMessage := Parse(bytes.TrimSpace(data)); isMessage && message.IsResponse() {
			last = message
		}
	}

	return last
}
