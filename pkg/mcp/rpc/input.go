package rpc

import "encoding/json"

// MethodElicit is how a server asks a person for something in the middle
// of a call.
const MethodElicit = "elicitation/create"

// CodeURLRequired is the error of revision 2025-11-25 for a call that
// needs a person to open a link first.
const CodeURLRequired = -32042

// Input says which requests for input a client can show a person.
type Input uint8

const (
	// InputForm is a form the client shows.
	InputForm Input = 1 << iota

	// InputURL is a link the client offers to open.
	InputURL
)

// InputOf reads what a client's capabilities say about requests for
// input. `"elicitation": {}` means forms, as the protocol defines it.
func InputOf(capabilities json.RawMessage) Input {
	var declared struct {
		Elicitation *struct {
			Form json.RawMessage `json:"form"`
			URL  json.RawMessage `json:"url"`
		} `json:"elicitation"`
	}

	if decodeErr := json.Unmarshal(capabilities, &declared); decodeErr != nil || declared.Elicitation == nil {
		return 0
	}

	var input Input

	if declared.Elicitation.URL != nil {
		input |= InputURL
	}

	if declared.Elicitation.Form != nil || declared.Elicitation.URL == nil {
		input |= InputForm
	}

	return input
}

// Capabilities returns the capabilities of a client that can show this,
// and nothing else.
func (input Input) Capabilities() json.RawMessage {
	switch input & (InputForm | InputURL) {
	case InputForm | InputURL:
		return json.RawMessage(`{"elicitation":{"form":{},"url":{}}}`)
	case InputForm:
		return json.RawMessage(`{"elicitation":{"form":{}}}`)
	case InputURL:
		return json.RawMessage(`{"elicitation":{"url":{}}}`)
	default:
		return json.RawMessage(`{}`)
	}
}
