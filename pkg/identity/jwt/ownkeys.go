package jwt

import (
	"context"
	"fmt"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/go-jose/go-jose/v4"
	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/config"
)

// ownKeys checks signatures with the public keys of the configuration, for
// a machine that signs its own tokens. A token names its key by `kid`. No
// request leaves the gateway for it, so a key that is gone from the
// configuration is refused from the next start on.
type ownKeys struct {
	keys map[string]jose.JSONWebKey
}

var _ oidc.KeySet = (*ownKeys)(nil)

func newOwnKeys(settings config.Issuer) (*ownKeys, humane.Error) {
	keys, keysErr := settings.PublicKeys()
	if keysErr != nil {
		return nil, keysErr
	}

	found := &ownKeys{keys: make(map[string]jose.JSONWebKey, len(keys))}
	for _, key := range keys {
		found.keys[key.KeyID] = key
	}

	return found, nil
}

// VerifySignature implements oidc.KeySet.
func (keys *ownKeys) VerifySignature(_ context.Context, token string) ([]byte, error) { //nolint:golint-sl,nolintlint // The signature of oidc.KeySet.
	signed, parseErr := jose.ParseSignedCompact(token, config.SignatureAlgorithms())
	if parseErr != nil {
		return nil, humane.Wrap(parseErr, "The token is not signed in a way a public key can check.", "Sign it with EdDSA, ES256 or another signature of a key pair.")
	}

	if len(signed.Signatures) != 1 {
		return nil, humane.New("The token has more than one signature.", "Sign it once.")
	}

	header := signed.Signatures[0].Header

	key, known := keys.keys[header.KeyID]
	if !known || header.KeyID == "" {
		return nil, humane.New(fmt.Sprintf("No key of this issuer has the ID %q.", header.KeyID), "Put the `kid` of the key that signed the token into its header.", "Ask an administrator whether the key is still in the gateway's configuration.")
	}

	if key.Algorithm != "" && key.Algorithm != header.Algorithm {
		return nil, humane.New(fmt.Sprintf("The key %q is for %s, and the token is signed with %s.", key.KeyID, key.Algorithm, header.Algorithm), "Sign the token with the algorithm of its key.")
	}

	payload, verifyErr := signed.Verify(key.Key)
	if verifyErr != nil {
		return nil, humane.Wrap(verifyErr, "The signature doesn't fit the key.", "Sign the token with the private key that belongs to the public key in the gateway's configuration.")
	}

	return payload, nil
}
