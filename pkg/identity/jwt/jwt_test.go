package jwt_test

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/identity"
	"github.com/spechtlabs/ai-gateway/pkg/identity/jwt"
	"github.com/spechtlabs/ai-gateway/pkg/mockprovider"
)

// newIssuer starts an issuer and returns its address and a token for eva.
func newIssuer(t *testing.T) (string, string) {
	t.Helper()

	listener := httptest.NewUnstartedServer(nil)
	address := "http://" + listener.Listener.Addr().String()

	server, newErr := mockprovider.New(address)
	if newErr != nil {
		t.Fatal(newErr)
	}

	listener.Config.Handler = server.Handler()
	listener.Start()
	t.Cleanup(listener.Close)

	response, getErr := http.Get(address + "/token?user=eva&groups=engineering,admin")
	if getErr != nil {
		t.Fatal(getErr)
	}
	defer func() { _ = response.Body.Close() }()

	token, readErr := io.ReadAll(response.Body)
	if readErr != nil {
		t.Fatal(readErr)
	}

	return address, string(token)
}

func TestVerify(t *testing.T) {
	t.Parallel()

	address, token := newIssuer(t)
	_, foreign := newIssuer(t)
	parts := strings.Split(token, ".")
	foreignParts := strings.Split(foreign, ".")

	cases := []struct {
		name      string
		token     string
		change    func(issuer *config.Issuer)
		later     time.Duration
		wantError string
	}{
		{name: "valid"},
		{name: "keys from a fixed address", change: func(issuer *config.Issuer) { issuer.JWKSURL = address + "/jwks" }},
		{name: "keys can't be loaded", change: func(issuer *config.Issuer) { issuer.JWKSURL = address + "/missing" }, wantError: "can't be reached"},
		{name: "expired", later: 2 * time.Hour, wantError: "expired"},
		{name: "too old", later: 30 * time.Minute, change: func(issuer *config.Issuer) { issuer.MaxTokenAge = 20 * time.Minute }, wantError: "older"},
		{name: "for another app", change: func(issuer *config.Issuer) { issuer.Audiences = []string{"other"} }, wantError: "another application"},
		{name: "claim doesn't match", change: func(issuer *config.Issuer) { issuer.Match = map[string]string{"email": "x"} }, wantError: "wrong value"},
		{name: "no user", change: func(issuer *config.Issuer) { issuer.UserClaim = "oid" }, wantError: `no claim "oid"`},
		{name: "unknown issuer", token: foreign, wantError: "not accepted"},
		{name: "signed by someone else", token: parts[0] + "." + parts[1] + "." + foreignParts[2], wantError: "could not be verified"},
		{name: "no signature", token: "eyJhbGciOiJub25lIn0." + parts[1] + ".", wantError: "could not be verified"},
		{name: "an API key", token: "sk-ant-123", wantError: "not a JWT"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			settings := config.Issuer{Name: "test", Issuer: address, Audiences: []string{mockprovider.Audience}, UserClaim: "sub", NameClaim: "email", GroupsClaim: "roles", Groups: []string{"everyone"}}
			if tc.change != nil {
				tc.change(&settings)
			}

			given := tc.token
			if given == "" {
				given = token
			}

			verifier := jwt.New([]config.Issuer{settings}, jwt.WithClock(func() time.Time { return time.Now().Add(tc.later) }))

			principal, verifyErr := verifier.Verify(t.Context(), given)
			if tc.wantError != "" {
				if verifyErr == nil || !strings.Contains(verifyErr.Error(), tc.wantError) {
					t.Fatalf("error = %v, want %q", verifyErr, tc.wantError)
				}

				if got := errors.Is(verifyErr, identity.ErrIssuerUnreachable); got != strings.Contains(tc.wantError, "reached") {
					t.Errorf("unreachable = %t for %v", got, verifyErr)
				}

				return
			}

			if verifyErr != nil {
				t.Fatal(verifyErr.Display())
			}

			if principal.ID != "test:eva" || !slices.Equal(principal.Groups, []string{"admin", "engineering", "everyone"}) {
				t.Errorf("principal = %+v", principal)
			}
		})
	}
}
