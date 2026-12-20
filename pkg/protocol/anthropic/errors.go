package anthropic

import (
	"encoding/json"
	"net/http"
	"slices"

	"github.com/spechtlabs/ai-gateway/pkg/protocol"
)

// errorBody is the format Anthropic clients expect.
type errorBody struct {
	Type      string      `json:"type"`
	Error     errorDetail `json:"error"`
	RequestID string      `json:"request_id,omitempty"`
}

type errorDetail struct {
	Type    string `json:"type"`
	Message string `json:"message"`

	// Code is the gateway's own code. Anthropic's clients look at the type
	// and the status and pass a field they don't know on.
	Code protocol.Code `json:"aigw_code"`
}

// errorTypes are Anthropic's names for status codes.
var errorTypes = map[int]string{
	http.StatusBadRequest:            "invalid_request_error",
	http.StatusUnauthorized:          "authentication_error",
	http.StatusForbidden:             "permission_error",
	http.StatusNotFound:              "not_found_error",
	http.StatusRequestEntityTooLarge: "request_too_large",
	http.StatusTooManyRequests:       "rate_limit_error",
	http.StatusGatewayTimeout:        "timeout_error",
	http.StatusServiceUnavailable:    "overloaded_error",
}

// WriteError implements protocol.Codec.
func (Codec) WriteError(writer http.ResponseWriter, failure protocol.Failure) {
	protocol.SetRetry(writer.Header(), failure)
	writer.Header().Set("Content-Type", "application/json")
	writer.WriteHeader(failure.Status)

	// The client is gone when this fails, so there is nobody left to tell.
	_, _ = writer.Write(encode(failure))
}

// StreamError implements protocol.Codec.
func (Codec) StreamError(failure protocol.Failure) []byte {
	return slices.Concat([]byte("event: error\ndata: "), encode(failure), []byte("\n\n"))
}

func encode(failure protocol.Failure) []byte {
	kind, known := errorTypes[failure.Status]
	if !known {
		kind = "api_error"
	}

	encoded, _ := json.Marshal(errorBody{ //nolint:errchkjson // Strings only.
		Type: "error", Error: errorDetail{Type: kind, Message: protocol.Message(failure.Problem), Code: failure.ErrorCode()}, RequestID: failure.RequestID,
	})

	return encoded
}
