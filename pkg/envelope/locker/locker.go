// Package locker seals what a request carried before it is stored, and
// opens it for somebody who may read it. Stored content is every prompt and
// every answer, so neither Redis nor Postgres, nor a backup of them, ever
// holds it in the clear.
//
// A replica seals the three bodies after the client has its answer. The
// worker that copies content to Postgres has no key and needs none. The
// admin API opens content for a reader, and for nobody else.
//
// The sealed bodies are one text:
//
//	aigw.content.v1.<key ID>.<base64url of nonce and ciphertext>
//
// The cipher is XChaCha20-Poly1305 with the gateway's sealing keys. The
// prefix, the key ID, the request ID and the user are authenticated along
// with the ciphertext, so the content of one request can't be put in the
// place of another's.
package locker

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/envelope/keyring"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// Prefix starts the sealed bodies of a request.
const Prefix = "aigw.content.v1."

// Locker seals and opens stored content. It is safe for concurrent use.
type Locker struct {
	keys *keyring.Keyring
}

// New returns a locker that uses the keys.
func New(keys *keyring.Keyring) *Locker {
	return &Locker{keys: keys}
}

// bodies is what is sealed.
type bodies struct {
	Sent      state.Body  `json:"sent"`
	Forwarded *state.Body `json:"forwarded,omitempty"`
	Answer    *state.Body `json:"answer,omitempty"`
}

// Seal returns the content with its bodies sealed. What stays readable is
// what a worker needs to store it: the request ID, the time and the user.
func (locker *Locker) Seal(content state.Content) (state.Content, humane.Error) {
	keyID, sealing, keyErr := locker.keys.Active()
	if keyErr != nil {
		return state.Content{}, keyErr
	}

	plain, encodeErr := json.Marshal(bodies{Sent: content.Sent, Forwarded: content.Forwarded, Answer: content.Answer})
	if encodeErr != nil {
		return state.Content{}, humane.Wrap(encodeErr, "The content of a request could not be written.", "Report this as a bug.")
	}

	nonce := make([]byte, sealing.NonceSize(), sealing.NonceSize()+len(plain)+sealing.Overhead())
	if _, randErr := rand.Read(nonce); randErr != nil {
		return state.Content{}, humane.Wrap(randErr, "The system has no random numbers.", "Check the operating system.")
	}

	head := Prefix + keyID + "."
	sealed := sealing.Seal(nonce, nonce, plain, bound(head, content))

	return state.Content{
		RequestID: content.RequestID, StartedAt: content.StartedAt, User: content.User,
		Sealed: head + base64.RawURLEncoding.EncodeToString(sealed),
	}, nil
}

// Open returns the content with its bodies readable. Content that was
// stored before the gateway sealed it is returned as it is.
func (locker *Locker) Open(content state.Content) (state.Content, humane.Error) {
	if content.Sealed == "" {
		return content, nil
	}

	damaged := humane.New("The stored content of this request can't be opened.",
		"It was changed after it was stored, or it belongs to another request. Check who can write to the database.")

	rest, ours := strings.CutPrefix(content.Sealed, Prefix)
	keyID, encoded, complete := strings.Cut(rest, ".")

	if !ours || !complete {
		return state.Content{}, damaged
	}

	sealing, known := locker.keys.Get(keyID)
	if !known {
		return state.Content{}, humane.New(fmt.Sprintf("The stored content of this request is sealed with the key %q, which this gateway doesn't have.", keyID),
			"Give the admin role the same `sealing.keys` as the replicas, and keep an old key until the content it sealed has ended.")
	}

	sealed, decodeErr := base64.RawURLEncoding.Strict().DecodeString(encoded)
	if decodeErr != nil || len(sealed) < sealing.NonceSize() {
		return state.Content{}, damaged
	}

	plain, openErr := sealing.Open(nil, sealed[:sealing.NonceSize()], sealed[sealing.NonceSize():], bound(Prefix+keyID+".", content))
	if openErr != nil {
		return state.Content{}, damaged
	}

	var opened bodies
	if parseErr := json.Unmarshal(plain, &opened); parseErr != nil {
		return state.Content{}, damaged
	}

	return state.Content{
		RequestID: content.RequestID, StartedAt: content.StartedAt, User: content.User,
		Sent: opened.Sent, Forwarded: opened.Forwarded, Answer: opened.Answer,
	}, nil
}

// bound is what is authenticated with the ciphertext and not part of it.
func bound(head string, content state.Content) []byte {
	return []byte(head + "\x00" + content.RequestID + "\x00" + content.User)
}
