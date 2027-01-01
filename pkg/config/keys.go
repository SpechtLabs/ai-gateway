package config

import (
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/go-jose/go-jose/v4"
	humane "github.com/sierrasoftworks/humane-errors-go"
)

// MaxOwnKeyTokenAge is the longest `maxTokenAge` of an issuer whose keys are
// in the configuration. Nobody but the gateway limits the life of a token
// that a machine signs for itself.
const MaxOwnKeyTokenAge = time.Hour

// keyAdvice is what to do about a key that can't stay in the file.
const keyAdvice = "Write the public key as a JSON Web Key with `kid`, `kty` and its public fields, such as `crv` and `x` for Ed25519."

// SignatureAlgorithms are the signatures a public key can check. A shared
// secret can't be one of them: whoever can check with it can also sign.
func SignatureAlgorithms() []jose.SignatureAlgorithm {
	return []jose.SignatureAlgorithm{
		jose.RS256, jose.RS384, jose.RS512, jose.ES256, jose.ES384, jose.ES512, jose.PS256, jose.PS384, jose.PS512, jose.EdDSA,
	}
}

// privateFields are the members of a JSON Web Key that only a private or a
// shared key has.
func privateFields() []string {
	return []string{"d", "p", "q", "dp", "dq", "qi", "oth", "k"}
}

// OwnKeys reports whether the keys of the issuer are in the configuration.
// The gateway asks such an issuer for nothing: its address is only the
// value of the `iss` claim.
func (issuer Issuer) OwnKeys() bool {
	return len(issuer.Keys) != 0
}

// PublicKeys returns the keys of an issuer that are in the configuration, in
// their order. It refuses a private or a shared key, a key without an ID of
// its own, and whatever is no key a signature can be checked with.
func (issuer Issuer) PublicKeys() ([]jose.JSONWebKey, humane.Error) {
	keys := make([]jose.JSONWebKey, 0, len(issuer.Keys))
	taken := map[string]bool{}

	for position, fields := range issuer.Keys {
		key, keyErr := publicKey(fields)
		if keyErr != nil {
			return nil, humane.Wrap(keyErr, fmt.Sprintf("Key %d of issuer %q can't be used.", position+1, issuer.Name), keyErr.Advice()...)
		}

		if taken[key.KeyID] {
			return nil, humane.New(fmt.Sprintf("Two keys of issuer %q have the `kid` %q.", issuer.Name, key.KeyID),
				"Give every key a `kid` of its own. A token names the key that signed it by this ID.")
		}

		taken[key.KeyID] = true

		keys = append(keys, key)
	}

	return keys, nil
}

func publicKey(fields map[string]string) (jose.JSONWebKey, humane.Error) {
	private := "The private key must never be in this file: it stays on the machine that signs, and the gateway needs the public key alone."

	for _, name := range privateFields() {
		if _, found := fields[name]; found {
			return jose.JSONWebKey{}, humane.New(fmt.Sprintf("It has the field `%s`, which is part of a private key.", name), private, keyAdvice)
		}
	}

	if fields["kty"] == "oct" {
		return jose.JSONWebKey{}, humane.New("It is a shared secret (`kty: oct`).", "Use a key pair: whoever can check a signature with a shared secret can also sign with it.", private)
	}

	if fields["kid"] == "" {
		return jose.JSONWebKey{}, humane.New("It has no `kid`.", "Give every key a `kid` of its own. A token names the key that signed it by this ID.")
	}

	if use, stated := fields["use"]; stated && use != "sig" {
		return jose.JSONWebKey{}, humane.New(fmt.Sprintf("Its `use` is %q.", use), "Leave `use` out, or set it to `sig`: the key checks signatures.")
	}

	if algorithm, stated := fields["alg"]; stated && !slices.Contains(SignatureAlgorithms(), jose.SignatureAlgorithm(algorithm)) {
		return jose.JSONWebKey{}, humane.New(fmt.Sprintf("Its `alg` is %q, which is no signature a public key can check.", algorithm),
			"Leave `alg` out, or set it to the algorithm the machine signs with, such as `EdDSA` or `ES256`.")
	}

	encoded, encodeErr := json.Marshal(fields)
	if encodeErr != nil {
		return jose.JSONWebKey{}, humane.Wrap(encodeErr, "It can't be read.", keyAdvice)
	}

	var key jose.JSONWebKey
	if parseErr := key.UnmarshalJSON(encoded); parseErr != nil {
		return jose.JSONWebKey{}, humane.Wrap(parseErr, "It is no JSON Web Key.", keyAdvice)
	}

	if !key.Valid() || !key.IsPublic() {
		return jose.JSONWebKey{}, humane.New("It is no public key.", keyAdvice)
	}

	return key, nil
}
