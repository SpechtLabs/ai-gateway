package jwt_test

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/identity/jwt"
)

const (
	tenant   = "11111111-2222-4333-8444-555555555555"
	clientID = "66666666-7777-4888-8999-aaaaaaaaaaaa"
	person   = "bbbbbbbb-cccc-4ddd-8eee-ffffffffffff"
	service  = "99999999-8888-4777-8666-555555555555"
)

// signer signs tokens with any claims, and serves the key to check them.
type signer struct {
	sign jose.Signer
	keys string
}

func newSigner(t *testing.T) *signer {
	t.Helper()

	key, keyErr := rsa.GenerateKey(rand.Reader, 2048)
	if keyErr != nil {
		t.Fatal(keyErr)
	}

	signing, signerErr := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: jose.JSONWebKey{Key: key, KeyID: "test"}}, (&jose.SignerOptions{}).WithType("JWT"))
	if signerErr != nil {
		t.Fatal(signerErr)
	}

	set, encodeErr := json.Marshal(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: key.Public(), KeyID: "test", Algorithm: string(jose.RS256), Use: "sig"}}})
	if encodeErr != nil {
		t.Fatal(encodeErr)
	}

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write(set)
	}))
	t.Cleanup(server.Close)

	return &signer{sign: signing, keys: server.URL}
}

func (signer *signer) token(t *testing.T, now time.Time, claims map[string]any) string {
	t.Helper()

	claims["iat"], claims["nbf"], claims["exp"] = now.Unix(), now.Unix(), now.Add(time.Hour).Unix()

	payload, encodeErr := json.Marshal(claims)
	if encodeErr != nil {
		t.Fatal(encodeErr)
	}

	signed, signErr := signer.sign.Sign(payload)
	if signErr != nil {
		t.Fatal(signErr)
	}

	token, serializeErr := signed.CompactSerialize()
	if serializeErr != nil {
		t.Fatal(serializeErr)
	}

	return token
}

// A gateway that takes the place of a LiteLLM proxy accepts the tokens that
// one accepted, without a change to the app registrations: the issuers below
// are the ones of the migration guide, with a fixed address for the keys so
// that the test stays offline.
//
// The claims are the ones Microsoft and GitHub document:
// https://learn.microsoft.com/en-us/entra/identity-platform/access-token-claims-reference
// https://docs.github.com/en/actions/reference/security/oidc
func TestTokensALiteLLMDeploymentAccepts(t *testing.T) {
	t.Parallel()

	signing := newSigner(t)
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

	const (
		entraV2 = "https://login.microsoftonline.com/" + tenant + "/v2.0"
		entraV1 = "https://sts.windows.net/" + tenant + "/"
		github  = "https://token.actions.githubusercontent.com"
	)

	guide := []config.Issuer{
		{Name: "entra", Issuer: entraV2, JWKSURL: signing.keys, Audiences: []string{clientID}, UserClaim: "oid", NameClaim: "preferred_username", GroupsClaim: "roles", MaxTokenAge: 2 * time.Hour},
		{Name: "github-actions", Issuer: github, JWKSURL: signing.keys, Audiences: []string{"aigw"}, Match: map[string]string{"repository_owner_id": "4242"}, UserClaim: "repository", Groups: []string{"ci"}},
	}

	// An app registration whose manifest leaves `requestedAccessTokenVersion`
	// empty issues version 1.0 tokens: another issuer, and `upn` in place of
	// `preferred_username`. A registration that works with LiteLLM's
	// `.../v2.0` issuer issues 2.0 tokens, so this entry is only for one that
	// doesn't.
	withV1 := append(slices.Clone(guide), config.Issuer{
		Name: "entra-v1", Issuer: entraV1, JWKSURL: signing.keys, Audiences: []string{clientID, "api://" + clientID}, UserClaim: "oid", NameClaim: "upn", GroupsClaim: "roles", MaxTokenAge: 2 * time.Hour,
	})

	cases := []struct {
		name       string
		issuers    []config.Issuer
		claims     map[string]any
		wantID     string
		wantName   string
		wantGroups []string
		wantError  string
	}{
		{
			name: "a person, Entra access token 2.0", issuers: guide,
			claims: map[string]any{
				"iss": entraV2, "aud": clientID, "ver": "2.0", "tid": tenant, "oid": person, "sub": "pairwise-subject",
				"azp": "cccccccc-0000-4000-8000-000000000001", "azpacr": "0", "scp": "access_as_user",
				"preferred_username": "Eva.Example@example.com", "name": "Eva Example", "roles": []string{"internal_user"},
			},
			wantID: "entra:" + person, wantName: "Eva.Example@example.com", wantGroups: []string{"internal_user"},
		},
		{
			name: "a person without a role", issuers: guide,
			claims: map[string]any{"iss": entraV2, "aud": clientID, "ver": "2.0", "tid": tenant, "oid": person, "sub": "pairwise-subject", "preferred_username": "eva.example@example.com"},
			wantID: "entra:" + person, wantName: "eva.example@example.com",
		},
		{
			name: "an application with client credentials", issuers: guide,
			claims: map[string]any{
				"iss": entraV2, "aud": clientID, "ver": "2.0", "tid": tenant, "oid": service, "sub": service,
				"azp": "cccccccc-0000-4000-8000-000000000002", "azpacr": "1", "idtyp": "app", "roles": []string{"internal_user"},
			},
			wantID: "entra:" + service, wantGroups: []string{"internal_user"},
		},
		{
			name: "a GitHub Actions job", issuers: guide,
			claims: map[string]any{
				"iss": github, "aud": "aigw", "sub": "repo:example-org/code-review:ref:refs/heads/main", "repository": "example-org/code-review",
				"repository_owner": "example-org", "repository_owner_id": "4242", "repository_id": "1001", "ref": "refs/heads/main", "actor": "someone",
			},
			wantID: "github-actions:example-org/code-review", wantGroups: []string{"ci"},
		},
		{
			name: "a GitHub Actions job of another organization", issuers: guide,
			claims:    map[string]any{"iss": github, "aud": "aigw", "sub": "repo:other/thing:ref:refs/heads/main", "repository": "other/thing", "repository_owner_id": "7"},
			wantError: "wrong value",
		},
		{
			name: "a token for another application of the tenant", issuers: guide,
			claims:    map[string]any{"iss": entraV2, "aud": "00000003-0000-0000-c000-000000000000", "ver": "2.0", "oid": person, "preferred_username": "eva.example@example.com"},
			wantError: "another application",
		},
		{
			name: "an Entra access token 1.0, with the guide's issuers", issuers: guide,
			claims:    map[string]any{"iss": entraV1, "aud": "api://" + clientID, "ver": "1.0", "tid": tenant, "oid": person, "upn": "eva.example@example.com", "roles": []string{"internal_user"}},
			wantError: "not accepted",
		},
		{
			name: "an Entra access token 1.0, with an issuer for it", issuers: withV1,
			claims: map[string]any{"iss": entraV1, "aud": "api://" + clientID, "ver": "1.0", "tid": tenant, "oid": person, "upn": "eva.example@example.com", "roles": []string{"internal_user"}},
			wantID: "entra-v1:" + person, wantName: "eva.example@example.com", wantGroups: []string{"internal_user"},
		},
		{
			name: "the 2.0 token still works next to it", issuers: withV1,
			claims: map[string]any{"iss": entraV2, "aud": clientID, "ver": "2.0", "oid": person, "preferred_username": "eva.example@example.com", "roles": []string{"internal_user", "proxy_admin"}},
			wantID: "entra:" + person, wantName: "eva.example@example.com", wantGroups: []string{"internal_user", "proxy_admin"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			verifier := jwt.New(tc.issuers, jwt.WithClock(func() time.Time { return now.Add(time.Minute) }))

			principal, verifyErr := verifier.Verify(t.Context(), signing.token(t, now, tc.claims))
			if tc.wantError != "" {
				if verifyErr == nil || !strings.Contains(verifyErr.Error(), tc.wantError) {
					t.Fatalf("error = %v, want %q", verifyErr, tc.wantError)
				}

				return
			}

			if verifyErr != nil {
				t.Fatal(verifyErr.Display())
			}

			if principal.ID != tc.wantID || principal.Name != tc.wantName || !slices.Equal(principal.Groups, tc.wantGroups) {
				t.Errorf("principal = %+v, want %s %q %v", principal, tc.wantID, tc.wantName, tc.wantGroups)
			}
		})
	}
}
