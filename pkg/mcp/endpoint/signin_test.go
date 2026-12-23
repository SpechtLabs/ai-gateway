package endpoint_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/identity"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/endpoint"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/issuer"
)

const publicAddress = "https://ai.example.com"

// issued answers for tokens the gateway issued: each for one server.
type issued struct {
	// tokens say whose a token is and which server it is for.
	tokens map[string][2]string
	away   bool
}

func (known *issued) Check(_ context.Context, token, server string) (identity.Principal, string, humane.Error) {
	found, exists := known.tokens[token]

	switch {
	case known.away:
		return identity.Principal{}, "", identity.ErrIssuerUnreachable
	case !exists:
		return identity.Principal{}, "", issuer.ErrNoToken
	case found[1] != server:
		return identity.Principal{}, "", issuer.ErrOtherServer
	}

	return identity.Principal{ID: found[0]}, "Editor", nil
}

func TestClientsThatSignedInWithOAuth(t *testing.T) {
	t.Parallel()

	const (
		evaAtModern = issuer.AccessPrefix + "eva-modern"
		evaAtLegacy = issuer.AccessPrefix + "eva-legacy"
		goneAtAll   = issuer.AccessPrefix + "gone-modern"
		challenge   = `Bearer resource_metadata="` + publicAddress + `/.well-known/oauth-protected-resource/mcp/modern", scope="mcp"`
	)

	cases := []struct {
		name          string
		token         string
		away, blocked bool
		wantStatus    int
		wantChallenge string
	}{
		{name: "its own token", token: evaAtModern, wantStatus: http.StatusOK},
		{name: "no token says where to get one", wantStatus: http.StatusUnauthorized, wantChallenge: challenge},
		{name: "a token nobody issued", token: issuer.AccessPrefix + "made-up", wantStatus: http.StatusUnauthorized, wantChallenge: challenge + `, error="invalid_token"`},
		{name: "the token of another server", token: evaAtLegacy, wantStatus: http.StatusUnauthorized, wantChallenge: challenge + `, error="invalid_token"`},
		{name: "somebody the identity provider removed", token: goneAtAll, wantStatus: http.StatusForbidden},
		{name: "somebody who is blocked", token: evaAtModern, blocked: true, wantStatus: http.StatusForbidden},
		{name: "a token that can't be checked right now", token: evaAtModern, away: true, wantStatus: http.StatusServiceUnavailable},
		{name: "a token of the identity provider as before", token: evaToken, wantStatus: http.StatusOK},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			tokens := &issued{away: tc.away, tokens: map[string][2]string{
				evaAtModern: {"mock:eva", "modern"}, evaAtLegacy: {"mock:eva", "legacy"}, goneAtAll: {"mock:gone", "modern"},
			}}

			apply := func(principal identity.Principal) (identity.Principal, humane.Error) {
				if principal.ID == "mock:gone" {
					return principal, humane.Wrap(identity.ErrDeactivated, "Your account was removed.", "Ask an administrator.")
				}

				return principal, nil
			}

			built := newStack(t, endpoint.WithSignIn(tokens, apply, publicAddress, publicAddress, issuer.Features{Documents: true}))
			if tc.blocked {
				built.blocked["mock:eva"] = "left"
			}

			status, header, body := built.send(t, "modern", tc.token, modernHeader("tools/list"), modernBody("tools/list", ""))
			if status != tc.wantStatus {
				t.Fatalf("got %d %s, want %d", status, body, tc.wantStatus)
			}

			if got := header.Get("WWW-Authenticate"); got != tc.wantChallenge {
				t.Errorf("got the challenge %q, want %q", got, tc.wantChallenge)
			}
		})
	}
}

func TestWithoutTheSignInNothingOfItShows(t *testing.T) {
	t.Parallel()

	built := newStack(t)

	status, header, _ := built.send(t, "modern", "", modernHeader("tools/list"), modernBody("tools/list", ""))
	if status != http.StatusUnauthorized || header.Get("WWW-Authenticate") != "Bearer" {
		t.Errorf("got %d with %q, want 401 and a plain challenge", status, header.Get("WWW-Authenticate"))
	}

	if status, _, _ := built.send(t, "modern", issuer.AccessPrefix+"anything", modernHeader("tools/list"), modernBody("tools/list", "")); status != http.StatusUnauthorized {
		t.Errorf("a token in the gateway's own form got %d, want 401", status)
	}

	for _, path := range []string{issuer.PathServerMetadata, issuer.PathResourceMetadata + "/mcp/modern"} {
		if got := fetch(t, built, path).StatusCode; got != http.StatusNotFound {
			t.Errorf("%s answers with %d, want 404", path, got)
		}
	}
}

func fetch(t *testing.T, built *stack, path string) *http.Response {
	t.Helper()

	request, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, built.gateway.URL+path, http.NoBody)

	answer, sendErr := http.DefaultClient.Do(request)
	if sendErr != nil {
		t.Fatal(sendErr)
	}

	t.Cleanup(func() { _ = answer.Body.Close() })

	return answer
}

func TestTheDocumentsClientsFindTheSignInWith(t *testing.T) {
	t.Parallel()

	nobody := func(principal identity.Principal) (identity.Principal, humane.Error) { return principal, nil }
	built := newStack(t, endpoint.WithSignIn(&issued{}, nobody, publicAddress, publicAddress, issuer.Features{Documents: true}))

	read := func(path string) (map[string]any, http.Header) {
		answer := fetch(t, built, path)

		content, _ := io.ReadAll(answer.Body)

		var document map[string]any
		if answer.StatusCode != http.StatusOK || json.Unmarshal(content, &document) != nil {
			t.Fatalf("%s answers with %d %s, want a JSON document", path, answer.StatusCode, content)
		}

		return document, answer.Header
	}

	resource, header := read(issuer.PathResourceMetadata + "/mcp/modern")
	if resource["resource"] != publicAddress+"/mcp/modern" || header.Get("Access-Control-Allow-Origin") != "*" {
		t.Errorf("got %v with %v, want the server's exact address, readable from any origin", resource, header)
	}

	// Which servers exist is for people who are signed in.
	unknown, _ := read(issuer.PathResourceMetadata + "/mcp/no-such-server")
	if unknown["resource"] != publicAddress+"/mcp/no-such-server" || len(unknown) != len(resource) {
		t.Errorf("a name that doesn't exist gets %v, want the same document as one that does", unknown)
	}

	for _, path := range []string{issuer.PathServerMetadata, issuer.PathServerMetadata + "/mcp/modern"} {
		server, _ := read(path)
		if server["issuer"] != publicAddress || !strings.HasSuffix(server["token_endpoint"].(string), issuer.PathToken) || server["registration_endpoint"] != nil {
			t.Errorf("%s has %v, want the origin as issuer and no registration", path, server)
		}

		if methods, _ := server["code_challenge_methods_supported"].([]any); len(methods) != 1 || methods[0] != "S256" {
			t.Errorf("%s offers the challenge methods %v, want S256 alone", path, methods)
		}
	}
}
