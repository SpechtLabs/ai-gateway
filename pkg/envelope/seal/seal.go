// Package seal is the format of a sealed value: encrypted content of a
// provider, wrapped by the gateway before a client gets it.
//
//	seal.go      sealing and opening
//	contents.go  what is inside
//	errors.go    why a value can't be opened
//
// A sealed value looks like this:
//
//	aigw.sealed.v1.<key ID>.<base64url of nonce and ciphertext>
//
// It consists of letters, digits, `.`, `_` and `-` only. It therefore needs
// no escaping, however deeply it is nested in JSON strings, and the prefix
// identifies it wherever it turns up. The prefix and the key ID are
// authenticated along with the ciphertext.
//
// A format change takes two releases: read both first, then write the new
// one. Old and new replicas run side by side during a rollout.
package seal

import (
	"crypto/rand"
	"encoding/base64"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/envelope"
	"github.com/spechtlabs/ai-gateway/pkg/envelope/keyring"
)

// Prefix starts every sealed value.
const Prefix = "aigw.sealed.v1."

// litellmPrefix starts the values that LiteLLM wrapped. Sessions that began
// there still carry them.
const litellmPrefix = "litellm_enc:"

// Content is what a sealed value holds.
type Content struct {
	// Origin is the upstream that produced the payload.
	Origin envelope.Origin

	// UserID is the person it was produced for.
	UserID string

	// Payload is the provider's value, exactly as it was.
	Payload string

	// Summary is the plain text that replaces a compaction at another
	// provider. It is empty for everything else.
	Summary string
}

// Sealer seals and opens values. It is safe for concurrent use.
type Sealer struct {
	keys *keyring.Keyring
}

// New returns a sealer that uses the keys.
func New(keys *keyring.Keyring) *Sealer {
	return &Sealer{keys: keys}
}

// IsSealed reports whether the value has our prefix. It may still be
// damaged.
func IsSealed(value string) bool {
	return strings.HasPrefix(value, Prefix)
}

// Seal wraps the content. Two calls never return the same value.
func (sealer *Sealer) Seal(content Content) (string, humane.Error) {
	keyID, sealing, keyErr := sealer.keys.Active()
	if keyErr != nil {
		return "", keyErr
	}

	plain, encodeErr := encode(content)
	if encodeErr != nil {
		return "", encodeErr
	}

	head := Prefix + keyID + "."
	nonce := make([]byte, sealing.NonceSize(), sealing.NonceSize()+len(plain)+sealing.Overhead())

	if _, randErr := rand.Read(nonce); randErr != nil {
		return "", humane.Wrap(randErr, "The system has no random numbers.", "Check the operating system.")
	}

	sealed := sealing.Seal(nonce, nonce, plain, []byte(head))

	return head + base64.RawURLEncoding.EncodeToString(sealed), nil
}

// Open returns what is inside a value. The error is a *ForeignError,
// *UnknownKeyError, *DamagedError or *UserError.
func (sealer *Sealer) Open(value, userID string) (Content, humane.Error) {
	rest, ours := strings.CutPrefix(value, Prefix)
	if !ours {
		return Content{}, newForeignError(strings.HasPrefix(value, litellmPrefix))
	}

	keyID, encoded, complete := strings.Cut(rest, ".")
	if !complete {
		return Content{}, newDamagedError()
	}

	sealing, known := sealer.keys.Get(keyID)
	if !known {
		return Content{}, newUnknownKeyError(keyID)
	}

	// Strict refuses a second spelling of the same bytes.
	sealed, decodeErr := base64.RawURLEncoding.Strict().DecodeString(encoded)
	if decodeErr != nil || len(sealed) < sealing.NonceSize() {
		return Content{}, newDamagedError()
	}

	nonce, ciphertext := sealed[:sealing.NonceSize()], sealed[sealing.NonceSize():]

	plain, openErr := sealing.Open(nil, nonce, ciphertext, []byte(Prefix+keyID+"."))
	if openErr != nil {
		return Content{}, newDamagedError()
	}

	content, valid := decode(plain)
	if !valid {
		return Content{}, newDamagedError()
	}

	if content.UserID != userID {
		return Content{}, newUserError()
	}

	return content, nil
}
