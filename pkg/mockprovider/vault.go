package mockprovider

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"slices"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/envelope/seal"
)

const (
	// contentPrefix starts OpenAI's encrypted content.
	contentPrefix = "gAAAA"

	// signaturePrefix starts the signature of Claude's thinking.
	signaturePrefix = "Eq"

	// litellmPrefix starts content that LiteLLM has wrapped.
	litellmPrefix = "litellm_enc:"

	// codeEncrypted is OpenAI's and Azure's code for unreadable content.
	codeEncrypted = "invalid_encrypted_content"
)

// vault encrypts content that only the same provider can read. The key comes
// from the provider's name, so that conversations survive a restart.
type vault struct {
	cipher cipher.AEAD
}

func newVault(name string) vault {
	key := sha256.Sum256([]byte("aigw-mock provider key " + name))
	block, _ := aes.NewCipher(key[:]) // Fails only for a wrong key size.
	sealed, _ := cipher.NewGCMWithRandomNonce(block)

	return vault{cipher: sealed}
}

// hide encrypts a text. The prefix also says what the value may be used for.
func (vault vault) hide(prefix, text string) string {
	return prefix + base64.RawURLEncoding.EncodeToString(vault.cipher.Seal(nil, nil, []byte(text), []byte(prefix)))
}

// reveal decrypts a value of hide, if it is from this provider.
func (vault vault) reveal(prefix, value string) (string, bool) {
	encoded, hasPrefix := strings.CutPrefix(value, prefix)
	if !hasPrefix {
		return "", false
	}

	raw, decodeErr := base64.RawURLEncoding.DecodeString(encoded)
	if decodeErr != nil {
		return "", false
	}

	text, openErr := vault.cipher.Open(nil, nil, raw, []byte(prefix))

	return string(text), openErr == nil
}

// foreign returns the first encrypted value this provider can't read, at any
// depth.
func (vault vault) foreign(value gjson.Result) (string, bool) {
	found, unreadable := "", false

	value.ForEach(func(key, member gjson.Result) bool {
		switch {
		case member.Type == gjson.String:
			found, unreadable = vault.foreignText(value, key.String(), member.String())
		case key.String() == "tools", key.String() == "input" && value.Get("type").String() == "tool_use":
			// Definitions and arguments of the client, whose names mean nothing.
		case member.IsObject(), member.IsArray():
			found, unreadable = vault.foreign(member)
		}

		return !unreadable
	})

	return found, unreadable
}

func (vault vault) foreignText(owner gjson.Result, key, text string) (string, bool) {
	switch {
	case text == "":
		return "", false
	case key == "encrypted_content", key == "encrypted_index", key == "data" && owner.Get("type").String() == "reasoning.encrypted":
		_, readable := vault.reveal(contentPrefix, text)

		return text, !readable
	case key == "arguments":
		var names []string
		for _, name := range owner.Get("encrypted_function_args").Array() {
			names = append(names, name.String())
		}

		return vault.foreignArgument(gjson.Parse(text), names)
	default:
		return "", false
	}
}

// foreignArgument checks the arguments of a function call. Codex drops
// `encrypted_function_args` before it sends a call back, so a value also
// counts as encrypted if it looks like it. Readable text passes: what real
// providers do with it, when the tool's schema asks for encryption, isn't
// documented.
func (vault vault) foreignArgument(arguments gjson.Result, names []string) (string, bool) {
	found, unreadable := "", false

	arguments.ForEach(func(key, member gjson.Result) bool {
		text := member.String()

		switch {
		case member.IsObject(), member.IsArray():
			found, unreadable = vault.foreignArgument(member, nil)
		case slices.Contains(names, key.String()), looksEncrypted(text):
			_, readable := vault.reveal(contentPrefix, text)
			found, unreadable = text, !readable
		}

		return !unreadable
	})

	return found, unreadable
}

func looksEncrypted(text string) bool {
	return strings.HasPrefix(text, contentPrefix) || strings.HasPrefix(text, seal.Prefix) || strings.HasPrefix(text, litellmPrefix)
}

// encryptedProblem words the refusal. Only the message is known for Bedrock,
// so the rest of its error is a guess.
func encryptedProblem(value string, wording Wording) *problem {
	if wording == WordingBedrock {
		return &problem{status: http.StatusBadRequest, code: "validation_error", message: "invalid encrypted protected value"}
	}

	return &problem{
		status: http.StatusBadRequest, code: codeEncrypted,
		message: "The encrypted content " + value[:min(len(value), 4)] + "... could not be verified. Reason: Encrypted content could not be decrypted or parsed.",
	}
}
