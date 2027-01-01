package jwt_test

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/identity/jwt"
)

// fields returns a public key as the configuration holds it.
func fields(t *testing.T, key any, id string) map[string]string {
	t.Helper()

	encoded, encodeErr := json.Marshal(jose.JSONWebKey{Key: key, KeyID: id})
	if encodeErr != nil {
		t.Fatal(encodeErr)
	}

	var written map[string]string
	if decodeErr := json.Unmarshal(encoded, &written); decodeErr != nil {
		t.Fatal(decodeErr)
	}

	return written
}

// signed returns a token. A nil key leaves it without a signature, with the
// algorithm `none`.
func signed(t *testing.T, algorithm jose.SignatureAlgorithm, key any, id string, claims map[string]any) string {
	t.Helper()

	payload, encodeErr := json.Marshal(claims)
	if encodeErr != nil {
		t.Fatal(encodeErr)
	}

	if key == nil {
		return base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none","kid":"`+id+`"}`)) + "." + base64.RawURLEncoding.EncodeToString(payload) + "."
	}

	signer, signerErr := jose.NewSigner(jose.SigningKey{Algorithm: algorithm, Key: jose.JSONWebKey{Key: key, KeyID: id}}, (&jose.SignerOptions{}).WithType("JWT"))
	if signerErr != nil {
		t.Fatal(signerErr)
	}

	object, signErr := signer.Sign(payload)
	if signErr != nil {
		t.Fatal(signErr)
	}

	token, serializeErr := object.CompactSerialize()
	if serializeErr != nil {
		t.Fatal(serializeErr)
	}

	return token
}

// confused returns a token signed with HMAC and the bytes of a public key as
// the secret: what a verifier accepts that takes the algorithm from the
// token and the key from its own store.
func confused(t *testing.T, public ed25519.PublicKey, id string, claims map[string]any) string {
	t.Helper()

	payload, encodeErr := json.Marshal(claims)
	if encodeErr != nil {
		t.Fatal(encodeErr)
	}

	head := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT","kid":"`+id+`"}`)) + "." + base64.RawURLEncoding.EncodeToString(payload)
	mac := hmac.New(sha256.New, public)
	mac.Write([]byte(head))

	return head + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// A machine that signs its own tokens is verified with the public keys of
// the configuration, and with nothing it sends itself.
func TestOwnKeys(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)

	edPublic, edPrivate, edErr := ed25519.GenerateKey(rand.Reader)
	if edErr != nil {
		t.Fatal(edErr)
	}

	_, otherPrivate, otherErr := ed25519.GenerateKey(rand.Reader)
	if otherErr != nil {
		t.Fatal(otherErr)
	}

	ecPrivate, ecErr := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if ecErr != nil {
		t.Fatal(ecErr)
	}

	pinned := fields(t, &ecPrivate.PublicKey, "ec-2026")
	pinned["alg"], pinned["use"] = "ES256", "sig"

	// Nothing answers at this address: a request for keys would fail the test
	// by refusing every token.
	verifier := jwt.New([]config.Issuer{{
		Name: "needle", Issuer: "needle", Audiences: []string{"https://ai.example.com"}, UserClaim: "sub", MaxTokenAge: 10 * time.Minute,
		Groups: []string{"machines"}, Match: map[string]string{"role": "server"},
		Keys: []map[string]string{fields(t, edPublic, "ed-2026"), pinned},
	}}, jwt.WithClock(func() time.Time { return now }))

	claims := func(changes map[string]any) map[string]any {
		base := map[string]any{
			"iss": "needle", "sub": "needle-server", "aud": "https://ai.example.com", "role": "server",
			"iat": now.Add(-time.Minute).Unix(), "exp": now.Add(4 * time.Minute).Unix(), "jti": "1",
		}
		maps.Copy(base, changes)

		for name, value := range base {
			if value == nil {
				delete(base, name)
			}
		}

		return base
	}

	cases := []struct {
		name  string
		token string
		want  string
	}{
		{name: "Ed25519", token: signed(t, jose.EdDSA, edPrivate, "ed-2026", claims(nil))},
		{name: "ES256", token: signed(t, jose.ES256, ecPrivate, "ec-2026", claims(nil))},
		{name: "another private key", token: signed(t, jose.EdDSA, otherPrivate, "ed-2026", claims(nil)), want: "could not be verified"},
		{name: "a key ID nobody has", token: signed(t, jose.EdDSA, edPrivate, "ed-2025", claims(nil)), want: "could not be verified"},
		{name: "no key ID", token: signed(t, jose.EdDSA, edPrivate, "", claims(nil)), want: "could not be verified"},
		{name: "the ID of the other key", token: signed(t, jose.EdDSA, edPrivate, "ec-2026", claims(nil)), want: "could not be verified"},
		{name: "another audience", token: signed(t, jose.EdDSA, edPrivate, "ed-2026", claims(map[string]any{"aud": "https://other.example.com"})), want: "another application"},
		{name: "expired", token: signed(t, jose.EdDSA, edPrivate, "ed-2026", claims(map[string]any{"exp": now.Add(-time.Second).Unix()})), want: "expired"},
		{name: "too old, whatever its expiry says", token: signed(t, jose.EdDSA, edPrivate, "ed-2026", claims(map[string]any{"iat": now.Add(-11 * time.Minute).Unix(), "exp": now.Add(time.Hour).Unix()})), want: "older than"},
		{name: "no expiry", token: signed(t, jose.EdDSA, edPrivate, "ed-2026", claims(map[string]any{"exp": nil})), want: "doesn't say when it ends"},
		{name: "no time of issue", token: signed(t, jose.EdDSA, edPrivate, "ed-2026", claims(map[string]any{"iat": nil})), want: "doesn't say when it was issued"},
		{name: "issued in the future", token: signed(t, jose.EdDSA, edPrivate, "ed-2026", claims(map[string]any{"iat": now.Add(5 * time.Minute).Unix(), "exp": now.Add(10 * time.Minute).Unix()})), want: "in the future"},
		{name: "a clock that is a little ahead", token: signed(t, jose.EdDSA, edPrivate, "ed-2026", claims(map[string]any{"iat": now.Add(30 * time.Second).Unix()}))},
		{name: "a claim that has to match", token: signed(t, jose.EdDSA, edPrivate, "ed-2026", claims(map[string]any{"role": "laptop"})), want: "wrong value"},
		{name: "no signature at all", token: signed(t, "", nil, "ed-2026", claims(nil)), want: "could not be verified"},
		{name: "HMAC with the public key as the secret", token: confused(t, edPublic, "ed-2026", claims(nil)), want: "could not be verified"},
		{name: "another issuer", token: signed(t, jose.EdDSA, edPrivate, "ed-2026", claims(map[string]any{"iss": "haystack"})), want: "not accepted here"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			principal, verifyErr := verifier.Verify(t.Context(), tc.token)
			if tc.want != "" {
				if verifyErr == nil || !strings.Contains(verifyErr.Error(), tc.want) {
					t.Fatalf("error = %v, want %q", verifyErr, tc.want)
				}

				return
			}

			if verifyErr != nil {
				t.Fatal(verifyErr.Display())
			}

			if principal.ID != "needle:needle-server" || principal.Issuer != "needle" || len(principal.Groups) != 1 || principal.Groups[0] != "machines" {
				t.Errorf("principal = %+v", principal)
			}
		})
	}
}

// The algorithm a key is for is the only one it checks.
func TestOwnKeyKeepsItsAlgorithm(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)

	private, keyErr := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if keyErr != nil {
		t.Fatal(keyErr)
	}

	pinned := fields(t, &private.PublicKey, "k")
	pinned["alg"] = "ES384"

	verifier := jwt.New([]config.Issuer{{
		Name: "needle", Issuer: "needle", Audiences: []string{"a"}, UserClaim: "sub", MaxTokenAge: time.Minute, Keys: []map[string]string{pinned},
	}}, jwt.WithClock(func() time.Time { return now }))

	token := signed(t, jose.ES256, private, "k", map[string]any{"iss": "needle", "sub": "s", "aud": "a", "iat": now.Unix(), "exp": now.Add(time.Minute).Unix()})
	if _, verifyErr := verifier.Verify(t.Context(), token); verifyErr == nil {
		t.Error("a key for ES384 checked a signature with ES256")
	}
}
