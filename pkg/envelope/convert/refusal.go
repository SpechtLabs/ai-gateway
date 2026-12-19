package convert

import (
	"bytes"
	"net/http"
)

// Refused reports whether a provider's error means that it couldn't read
// encrypted content. Convert the request again with Everything set, retry
// once, and raise an alert: the check at the exit should have prevented it.
//
// Providers word it differently, and none documents all of its variants:
//
//   - OpenAI and Azure: code `invalid_encrypted_content`, and the message
//     "The encrypted content ... could not be verified".
//   - Bedrock: "invalid encrypted protected value".
//   - Anthropic: "Invalid `signature` in `thinking` block", and the same for
//     `data` in `redacted_thinking`.
func Refused(status int, body []byte) bool {
	if status != http.StatusBadRequest && status != http.StatusUnprocessableEntity {
		return false
	}

	// Quotes and backticks around the field names come and go.
	plain := bytes.Map(func(char rune) rune {
		switch char {
		case '`', '\'', '"', '\\':
			return -1
		default:
			return char
		}
	}, bytes.ToLower(body))

	if contains(plain, "invalid_encrypted_content") || contains(plain, "invalid encrypted protected value") {
		return true
	}

	if contains(plain, "encrypted content") && (contains(plain, "could not be verified") || contains(plain, "could not be decrypted")) {
		return true
	}

	return contains(plain, "invalid signature in thinking block") || contains(plain, "invalid data in redacted_thinking block")
}

func contains(body []byte, text string) bool {
	return bytes.Contains(body, []byte(text))
}
