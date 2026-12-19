package ir

import (
	"encoding/base64"
	"strings"

	"github.com/spechtlabs/ai-gateway/pkg/protocol/scan"
)

const (
	// ClaudePrefix starts an encrypted_content of the Responses format that
	// holds content blocks of Claude: base64 of one block, or of a list.
	ClaudePrefix = "aigw.claude.v1:"

	// OpenAIPrefix starts the data of a redacted_thinking block that holds a
	// reasoning item of the Responses format in base64.
	OpenAIPrefix = "aigw.gpt.v1:"
)

// Pack puts JSON into a string that clients keep and send back.
func Pack(prefix, content string) string {
	return prefix + base64.StdEncoding.EncodeToString([]byte(content))
}

// Unpack returns the JSON that Pack was given. It reports false for strings
// of anyone else.
func Unpack(prefix, packed string) (string, bool) {
	encoded, ours := strings.CutPrefix(packed, prefix)
	if !ours {
		return "", false
	}

	content, decodeErr := base64.StdEncoding.DecodeString(encoded)
	if decodeErr != nil || !scan.Valid(content) {
		return "", false
	}

	return string(content), true
}
