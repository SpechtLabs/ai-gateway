package protocol

import (
	"bytes"
	"encoding/json"
)

// EncodeError returns an error body as JSON. People read these in a
// terminal, so `<token>` stays `<token>`: encoding/json would write
// `\u003ctoken\u003e` for the sake of HTML pages, which this never is.
func EncodeError(body any) []byte {
	var encoded bytes.Buffer

	encoder := json.NewEncoder(&encoded)
	encoder.SetEscapeHTML(false)

	// Error bodies are strings only, which always encode.
	_ = encoder.Encode(body)

	return bytes.TrimRight(encoded.Bytes(), "\n")
}
