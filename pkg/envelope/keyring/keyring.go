// Package keyring holds the keys that protect encrypted content on its way
// through clients. Several can be read, and one is used for writing.
//
// A new key goes to all replicas for reading first and becomes the active
// one a release later. An old one stays for 90 days after it was last
// active, because losing it loses compacted conversations.
//
// The ring takes keys as bytes. Reading them from a secret store and
// unwrapping them with a key service is the caller's job.
package keyring

import (
	"crypto/cipher"
	"fmt"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"golang.org/x/crypto/chacha20poly1305"
)

// KeySize is the length of every key in bytes.
const KeySize = chacha20poly1305.KeySize

// maxIDLength keeps sealed values short.
const maxIDLength = 64

// Key is one key.
type Key struct {
	// ID names the key inside sealed values, readable by anyone. It
	// consists of letters, digits, `_` and `-`.
	ID string

	// Secret is KeySize random bytes.
	Secret []byte
}

// Keyring holds the keys. It is safe for concurrent use.
type Keyring struct {
	active  string
	ciphers map[string]cipher.AEAD
	problem humane.Error
}

// New returns a ring that writes with the active key and reads with all of
// them. Call Check before using it: a ring with a problem refuses to seal.
func New(active string, keys []Key) *Keyring {
	ring := &Keyring{active: active, ciphers: make(map[string]cipher.AEAD, len(keys))}

	for _, key := range keys {
		if addErr := ring.add(key); addErr != nil {
			ring.problem = addErr

			return ring
		}
	}

	if _, exists := ring.ciphers[active]; !exists {
		ring.problem = humane.New(fmt.Sprintf("The active sealing key %q is not among the keys.", active),
			"Set the active key to the ID of one of the keys.")
	}

	return ring
}

// add checks one key and prepares its cipher.
func (keyring *Keyring) add(key Key) humane.Error {
	if !validID(key.ID) {
		return humane.New(fmt.Sprintf("The sealing key ID %q is not usable.", key.ID),
			fmt.Sprintf("Use 1 to %d letters, digits, `_` and `-`.", maxIDLength))
	}

	if _, exists := keyring.ciphers[key.ID]; exists {
		return humane.New(fmt.Sprintf("The sealing key ID %q is used twice.", key.ID), "Give every key its own ID.")
	}

	if len(key.Secret) != KeySize {
		return humane.New(fmt.Sprintf("The sealing key %q has %d bytes instead of %d.", key.ID, len(key.Secret), KeySize),
			"Create one with `openssl rand -base64 32`.")
	}

	// XChaCha20-Poly1305 has nonces of 24 bytes, so random ones never repeat
	// in practice, no matter how many values one key seals.
	sealing, cipherErr := chacha20poly1305.NewX(key.Secret)
	if cipherErr != nil {
		return humane.Wrap(cipherErr, fmt.Sprintf("The sealing key %q is not usable.", key.ID), "Create a new one with `openssl rand -base64 32`.")
	}

	keyring.ciphers[key.ID] = sealing

	return nil
}

// Check reports why the ring can't be used, or nil.
func (keyring *Keyring) Check() humane.Error {
	return keyring.problem
}

// Active returns the key for new values.
func (keyring *Keyring) Active() (string, cipher.AEAD, humane.Error) {
	if keyring.problem != nil {
		return "", nil, humane.Wrap(keyring.problem, "There is no key to seal with.", "Correct the sealing keys in the configuration.")
	}

	return keyring.active, keyring.ciphers[keyring.active], nil
}

// Get returns the key with an ID, and whether the ring has it.
func (keyring *Keyring) Get(keyID string) (cipher.AEAD, bool) {
	sealing, exists := keyring.ciphers[keyID]

	return sealing, exists
}

// validID reports whether an ID can stand inside a sealed value.
func validID(keyID string) bool {
	if keyID == "" || len(keyID) > maxIDLength {
		return false
	}

	for _, char := range []byte(keyID) {
		letter := (char|0x20) >= 'a' && (char|0x20) <= 'z'
		digit := char >= '0' && char <= '9'

		if !letter && !digit && char != '_' && char != '-' {
			return false
		}
	}

	return true
}
