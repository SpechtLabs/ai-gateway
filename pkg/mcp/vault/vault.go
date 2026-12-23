// Package vault seals what MCP servers hand out for people before it is
// stored, and opens it for the request that needs it. Those are OAuth
// tokens, so neither Redis nor Postgres, nor a backup of them, ever holds
// one in the clear.
//
// A sealed secret is one text:
//
//	aigw.mcp.v1.<key ID>.<base64url of nonce and ciphertext>
//
// The cipher is XChaCha20-Poly1305 with the keys of `mcp.vault`. The
// prefix, the key ID, the kind of the entry, the person, the server and
// the issuer are authenticated along with the ciphertext, so the token of
// one person can't be put in the place of another's, and a token can't be
// moved to a server that sends it somewhere else.
//
// Nothing here returns a secret to a person. There is no way to read a
// token back out of the gateway.
package vault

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

// Prefix starts every sealed secret.
const Prefix = "aigw.mcp.v1."

// Tokens are what a server's authorization server gave one person.
type Tokens struct {
	// Access is the token that goes to the server.
	Access string `json:"access"`

	// Refresh gets the next one. Empty if the server gave none.
	Refresh string `json:"refresh,omitempty"`
}

// Registration is how the gateway is known at the authorization server of
// one MCP server, and where that authorization server is. It is written
// once, when the first person connects, and stays as it is from then on:
// a server that later names other addresses doesn't get anybody's code or
// refresh token sent there.
type Registration struct {
	// ClientID and ClientSecret are the gateway's client. The secret is
	// empty for a public client.
	ClientID     string `json:"clientId"`
	ClientSecret string `json:"clientSecret,omitempty"`

	// Registered is true if the gateway registered the client itself.
	Registered bool `json:"registered,omitempty"`

	// The endpoints of the authorization server.
	AuthorizationEndpoint string `json:"authorizationEndpoint"`
	TokenEndpoint         string `json:"tokenEndpoint"`
	RevocationEndpoint    string `json:"revocationEndpoint,omitempty"`

	// Resource is what the gateway names as the resource. Empty leaves
	// it out.
	Resource string `json:"resource,omitempty"`

	// Scopes are what the server asks for when nothing is configured.
	Scopes []string `json:"scopes,omitempty"`

	// SaysIssuer is true if the authorization server names itself in its
	// answer, which is then checked.
	SaysIssuer bool `json:"saysIssuer,omitempty"`

	// PostsSecret is true if the client secret goes into the form and not
	// into the `Authorization` header.
	PostsSecret bool `json:"postsSecret,omitempty"`
}

// Sealer seals and opens the secrets of the vault. It is safe for
// concurrent use.
type Sealer struct {
	keys *keyring.Keyring
}

// New returns a sealer that uses the keys.
func New(keys *keyring.Keyring) *Sealer {
	return &Sealer{keys: keys}
}

// Check fails if the keys can't be used.
func (sealer *Sealer) Check() humane.Error {
	return sealer.keys.Check()
}

// Seal returns the entry with the secret sealed into it. The secret is
// Tokens or a Registration.
func (sealer *Sealer) Seal(entry state.Vaulted, secret any) (state.Vaulted, humane.Error) {
	keyID, sealing, keyErr := sealer.keys.Active()
	if keyErr != nil {
		return state.Vaulted{}, humane.Wrap(keyErr, "The vault for MCP sign-ins has no key to seal with.", "Check `mcp.vault`.")
	}

	plain, encodeErr := json.Marshal(secret)
	if encodeErr != nil {
		return state.Vaulted{}, humane.Wrap(encodeErr, "A sign-in at an MCP server could not be written.", "Report this as a bug.")
	}

	nonce := make([]byte, sealing.NonceSize(), sealing.NonceSize()+len(plain)+sealing.Overhead())
	if _, randErr := rand.Read(nonce); randErr != nil {
		return state.Vaulted{}, humane.Wrap(randErr, "The system has no random numbers.", "Check the operating system.")
	}

	head := Prefix + keyID + "."
	entry.Sealed = head + base64.RawURLEncoding.EncodeToString(sealing.Seal(nonce, nonce, plain, bound(head, entry)))

	return entry, nil
}

// Open reads the secret of the entry into the target, which points to
// Tokens or to a Registration.
func (sealer *Sealer) Open(entry state.Vaulted, target any) humane.Error {
	damaged := humane.New(fmt.Sprintf("The stored sign-in at the MCP server %q can't be opened.", entry.Server),
		"It was changed after it was stored, or it belongs to somebody else. Disconnect and connect again, and check who can write to Redis and the database.")

	rest, ours := strings.CutPrefix(entry.Sealed, Prefix)
	keyID, encoded, complete := strings.Cut(rest, ".")

	if !ours || !complete {
		return damaged
	}

	sealing, known := sealer.keys.Get(keyID)
	if !known {
		return humane.New(fmt.Sprintf("The sign-in at the MCP server %q is sealed with the key %q, which this gateway doesn't have.", entry.Server, keyID),
			"Give every role the same `mcp.vault.keys`, and keep an old key until nothing is sealed with it.")
	}

	sealed, decodeErr := base64.RawURLEncoding.Strict().DecodeString(encoded)
	if decodeErr != nil || len(sealed) < sealing.NonceSize() {
		return damaged
	}

	plain, openErr := sealing.Open(nil, sealed[:sealing.NonceSize()], sealed[sealing.NonceSize():], bound(Prefix+keyID+".", entry))
	if openErr != nil {
		return damaged
	}

	if parseErr := json.Unmarshal(plain, target); parseErr != nil {
		return damaged
	}

	return nil
}

// Stale reports whether the entry is sealed with a key that is no longer
// the active one.
func (sealer *Sealer) Stale(entry state.Vaulted) bool {
	keyID, _, keyErr := sealer.keys.Active()

	return keyErr == nil && entry.Sealed != "" && !strings.HasPrefix(entry.Sealed, Prefix+keyID+".")
}

// bound is what is authenticated with the ciphertext and not part of it.
func bound(head string, entry state.Vaulted) []byte {
	return []byte(strings.Join([]string{head, entry.Kind, entry.User, entry.Server, entry.Issuer}, "\x00"))
}
