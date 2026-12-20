package jwt_test

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/identity/jwt"
)

// Elsewhere, an issuer whose keys aren't RSA was refused. Identity providers
// sign with elliptic curves too, and the kind of key is theirs to choose.
// Both ways to find the keys are tried: from the issuer's own description,
// and from a fixed address, where nobody says which kinds to expect.
func TestKeysOfEveryKind(t *testing.T) {
	t.Parallel()

	elliptical, ellipticErr := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	_, edwards, edwardsErr := ed25519.GenerateKey(rand.Reader)
	plain, plainErr := rsa.GenerateKey(rand.Reader, 2048)

	if ellipticErr != nil || edwardsErr != nil || plainErr != nil {
		t.Fatal(ellipticErr, edwardsErr, plainErr)
	}

	cases := []struct {
		name      string
		algorithm jose.SignatureAlgorithm
		key       crypto.Signer
	}{
		{name: "RSA", algorithm: jose.RS256, key: plain},
		{name: "RSA with PSS", algorithm: jose.PS256, key: plain},
		{name: "an elliptic curve", algorithm: jose.ES256, key: elliptical},
		{name: "an Edwards curve", algorithm: jose.EdDSA, key: edwards},
	}

	for _, tc := range cases {
		for _, fixed := range []bool{false, true} {
			name := tc.name + ", keys found by discovery"
			if fixed {
				name = tc.name + ", keys at a fixed address"
			}

			t.Run(name, func(t *testing.T) {
				t.Parallel()

				address, token := signedBy(t, tc.algorithm, tc.key)

				settings := config.Issuer{Issuer: address, Audiences: []string{"aigw"}, UserClaim: "sub"}
				if fixed {
					settings.JWKSURL = address + "/keys"
				}

				principal, verifyErr := jwt.New([]config.Issuer{settings}).Verify(t.Context(), token)
				if verifyErr != nil {
					t.Fatalf("a token signed with %s was refused: %s", tc.algorithm, verifyErr.Display())
				}

				if principal.ID == "" {
					t.Errorf("principal = %+v", principal)
				}
			})
		}
	}
}

// signedBy starts an issuer with one key and returns its address and a
// token it signed.
func signedBy(t *testing.T, algorithm jose.SignatureAlgorithm, key crypto.Signer) (string, string) {
	t.Helper()

	mux := http.NewServeMux()
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	mux.HandleFunc("GET /.well-known/openid-configuration", func(writer http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(writer).Encode(map[string]any{
			"issuer": server.URL, "jwks_uri": server.URL + "/keys", "authorization_endpoint": server.URL + "/authorize",
			"token_endpoint": server.URL + "/token", "id_token_signing_alg_values_supported": []string{string(algorithm)},
		})
	})
	mux.HandleFunc("GET /keys", func(writer http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(writer).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: key.Public(), KeyID: "k1", Algorithm: string(algorithm), Use: "sig"}}})
	})

	signer, signerErr := jose.NewSigner(jose.SigningKey{Algorithm: algorithm, Key: jose.JSONWebKey{Key: key, KeyID: "k1"}}, nil)
	if signerErr != nil {
		t.Fatal(signerErr)
	}

	now := time.Now()

	claims, claimsErr := json.Marshal(map[string]any{
		"iss": server.URL, "aud": "aigw", "sub": "eva", "iat": now.Unix(), "nbf": now.Add(-time.Minute).Unix(), "exp": now.Add(time.Hour).Unix(),
	})
	if claimsErr != nil {
		t.Fatal(claimsErr)
	}

	signed, signErr := signer.Sign(claims)
	if signErr != nil {
		t.Fatal(signErr)
	}

	token, serializeErr := signed.CompactSerialize()
	if serializeErr != nil {
		t.Fatal(serializeErr)
	}

	return server.URL, token
}
