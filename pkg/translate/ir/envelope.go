package ir

import (
	"encoding/base64"
	"slices"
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

	// ChatPrefix starts the signature of reasoning from Chat Completions.
	// The reasoning itself is the readable text next to it, and the content
	// is the name of the field it came in.
	ChatPrefix = "aigw.chat.v1:"
)

// Pack puts JSON into a string that clients keep and send back.
func Pack(prefix, content string) string {
	return prefix + base64.StdEncoding.EncodeToString([]byte(content))
}

// PackField signs the readable reasoning of a Chat Completions model with the
// field that it came in.
func PackField(field string) string {
	return Pack(ChatPrefix, `"`+field+`"`)
}

// UnpackField returns the field that PackField was given. It reports false
// for strings of anyone else.
func UnpackField(packed string) (string, bool) {
	content, ours := Unpack(ChatPrefix, packed)
	if !ours {
		return "", false
	}

	field := strings.Trim(content, `"`)

	return field, slices.Contains(ReasoningFields(), field)
}

// ReasoningFields are the names under which models return their reasoning in
// Chat Completions, which has no standard for it. Most use the first one.
// vLLM and some routers use the second, and some send both.
func ReasoningFields() []string {
	return []string{"reasoning_content", "reasoning"}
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
