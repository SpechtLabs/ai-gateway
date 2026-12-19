package protocol

import (
	"crypto/sha256"
	"encoding/hex"

	"github.com/tidwall/gjson"
)

// Opening returns a short hash of how a conversation began: its
// instructions and its first message, which every later turn repeats.
func Opening(instructions, messages gjson.Result) string {
	hash := sha256.New()
	hash.Write([]byte(instructions.Raw))
	hash.Write([]byte{0})

	// One message is all that the first turn has.
	if messages.IsArray() {
		hash.Write([]byte(messages.Get("0.role").Raw))
		hash.Write([]byte(messages.Get("0.content").String()))
	} else {
		hash.Write([]byte(messages.Raw))
	}

	return hex.EncodeToString(hash.Sum(nil)[:12])
}
