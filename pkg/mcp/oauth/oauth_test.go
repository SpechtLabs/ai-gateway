package oauth_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/mcp/mock"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/oauth"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/vault"
)

const callback = "https://gateway.example/auth/mcp/callback"

// protected starts a fake MCP server behind a fake authorization server.
func protected(t *testing.T) (*httptest.Server, *mock.Issuer, *oauth.Client) {
	t.Helper()

	issuer, mux := mock.NewIssuer(), http.NewServeMux()
	issuer.Register(mux)
	issuer.Protect(mux, "/mcp/private", mock.NewModern())

	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	return server, issuer, oauth.New(server.Client(), oauth.WithPlainHTTP(true))
}

// consent plays the person: it opens the page, allows, and returns what
// the browser would carry back to the gateway.
func consent(t *testing.T, server *httptest.Server, address, decision string) url.Values {
	t.Helper()

	browser := server.Client()
	browser.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	answer, getErr := browser.Get(address + "&decision=" + decision)
	if getErr != nil {
		t.Fatalf("the consent page: %v", getErr)
	}

	defer func() { _ = answer.Body.Close() }()

	target, parseErr := url.Parse(answer.Header.Get("Location"))
	if parseErr != nil || !strings.HasPrefix(target.String(), callback) {
		t.Fatalf("the consent page answered %d and sent the browser to %q", answer.StatusCode, target)
	}

	return target.Query()
}

func TestSignInFromDiscoveryToRevocation(t *testing.T) {
	server, issuer, client := protected(t)
	address := server.URL + "/mcp/private"

	found, findErr := client.Discover(t.Context(), address, "")
	if findErr != nil {
		t.Fatalf("Discover() = %v", findErr)
	}

	if found.Issuer != server.URL || found.Resource != address || len(found.Scopes) != 1 || found.Scopes[0] != "read" || !found.SaysIssuer {
		t.Fatalf("Discover() = %+v", found)
	}

	registration, registerErr := client.Registration(t.Context(), found, vault.Registration{Resource: found.Resource}, callback, "")
	if registerErr != nil || !registration.Registered || registration.ClientSecret == "" {
		t.Fatalf("Registration() = %+v, %v, want a client the gateway registered", registration, registerErr)
	}

	verifier, challenge, _ := oauth.Verifier()
	back := consent(t, server, oauth.AuthorizationURL(registration, callback, "state-1", challenge, found.Scopes), "allow")

	if back.Get("state") != "state-1" || back.Get("iss") != found.Issuer || back.Get("code") == "" {
		t.Fatalf("the browser came back with %v", back)
	}

	granted, exchangeErr := client.Exchange(t.Context(), registration, callback, back.Get("code"), verifier)
	if exchangeErr != nil || granted.Refresh == "" || granted.ExpiresAt.IsZero() || len(granted.Scopes) != 1 {
		t.Fatalf("Exchange() = %+v, %v", granted, exchangeErr)
	}

	if subject, valid := issuer.Valid(granted.Access); !valid || subject != "octocat" {
		t.Fatalf("the access token is not one of the issuer's")
	}

	// A code works once.
	var gone *oauth.InvalidGrantError
	if _, againErr := client.Exchange(t.Context(), registration, callback, back.Get("code"), verifier); !errors.As(againErr, &gone) {
		t.Fatalf("Exchange() of a used code = %v, want an InvalidGrantError", againErr)
	}

	next, refreshErr := client.Refresh(t.Context(), registration, granted.Refresh)
	if refreshErr != nil || next.Access == granted.Access || next.Refresh == granted.Refresh {
		t.Fatalf("Refresh() = %+v, %v, want new tokens", next, refreshErr)
	}

	revoked, revokeErr := client.Revoke(t.Context(), registration, next.Refresh)
	if !revoked || revokeErr != nil || issuer.Revoked() != 1 {
		t.Fatalf("Revoke() = %v, %v", revoked, revokeErr)
	}

	if _, afterErr := client.Refresh(t.Context(), registration, next.Refresh); !errors.As(afterErr, &gone) {
		t.Fatalf("Refresh() after Revoke = %v, want an InvalidGrantError", afterErr)
	}
}

func TestWrongVerifierAndDenial(t *testing.T) {
	server, _, client := protected(t)

	found, _ := client.Discover(t.Context(), server.URL+"/mcp/private", "")
	registration, _ := client.Registration(t.Context(), found, vault.Registration{}, callback, "")
	_, challenge, _ := oauth.Verifier()

	back := consent(t, server, oauth.AuthorizationURL(registration, callback, "s", challenge, nil), "allow")
	if _, exchangeErr := client.Exchange(t.Context(), registration, callback, back.Get("code"), "another-verifier"); exchangeErr == nil {
		t.Fatal("Exchange() with another verifier worked")
	}

	denied := consent(t, server, oauth.AuthorizationURL(registration, callback, "s", challenge, nil), "deny")
	if denied.Get("error") != "access_denied" || denied.Get("code") != "" {
		t.Fatalf("a denial came back as %v", denied)
	}
}

// TestDiscoverTrustsLittle feeds documents that point somewhere else.
func TestDiscoverTrustsLittle(t *testing.T) {
	cases := []struct {
		name     string
		resource string
		server   string
		problem  string
	}{
		{name: "a document of another issuer", server: `{"issuer":"https://evil.example","authorization_endpoint":"https://evil.example/a","token_endpoint":"https://evil.example/t"}`, problem: "issuer"},
		{name: "a token endpoint without TLS", server: `{"issuer":"ISSUER","authorization_endpoint":"https://ok.example/a","token_endpoint":"http://ok.example/t"}`, problem: "doesn't call"},
		{name: "no S256", server: `{"issuer":"ISSUER","authorization_endpoint":"https://ok.example/a","token_endpoint":"https://ok.example/t","code_challenge_methods_supported":["plain"]}`, problem: "PKCE"},
		{name: "no endpoints", server: `{"issuer":"ISSUER"}`, problem: "names no issuer"},
		{name: "no document", server: ``, problem: "no usable metadata"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var server *httptest.Server

			server = httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				if !strings.HasPrefix(request.URL.Path, "/.well-known/oauth-authorization-server") || tc.server == "" {
					writer.WriteHeader(http.StatusNotFound)

					return
				}

				_, _ = writer.Write([]byte(strings.ReplaceAll(tc.server, "ISSUER", server.URL)))
			}))
			defer server.Close()

			_, findErr := oauth.New(server.Client()).Discover(t.Context(), server.URL+"/mcp", "")
			if findErr == nil || !strings.Contains(findErr.Display(), tc.problem) {
				t.Fatalf("Discover() = %v, want a refusal about %q", findErr, tc.problem)
			}
		})
	}
}

// TestResourceOfAnotherServerIsIgnored: a metadata document that describes
// another resource is not this server's.
func TestResourceOfAnotherServerIsIgnored(t *testing.T) {
	var server *httptest.Server

	server = httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch {
		case strings.HasPrefix(request.URL.Path, "/.well-known/oauth-protected-resource"):
			_, _ = writer.Write([]byte(`{"resource":"https://other.example/mcp","authorization_servers":["https://evil.example"]}`))
		case request.URL.Path == "/.well-known/oauth-authorization-server":
			_, _ = writer.Write([]byte(`{"issuer":"` + server.URL + `","authorization_endpoint":"` + server.URL + `/a","token_endpoint":"` + server.URL + `/t"}`))
		default:
			writer.WriteHeader(http.StatusUnauthorized)
		}
	}))
	defer server.Close()

	found, findErr := oauth.New(server.Client()).Discover(t.Context(), server.URL+"/mcp", "")
	if findErr != nil || found.Issuer != server.URL || found.Resource != server.URL+"/mcp" {
		t.Fatalf("Discover() = %+v, %v, want the server's own origin as issuer", found, findErr)
	}
}

func TestRegistrationOrder(t *testing.T) {
	found := oauth.Metadata{
		Issuer: "https://issuer.example", AuthorizationEndpoint: "https://issuer.example/a", TokenEndpoint: "https://issuer.example/t",
		Methods: []string{"none", "client_secret_post"}, Documents: true,
	}
	client := oauth.New(http.DefaultClient)

	configured, configuredErr := client.Registration(t.Context(), found, vault.Registration{ClientID: "entered", ClientSecret: "s"}, callback, "https://gateway.example/oauth/client.json")
	if configuredErr != nil || configured.ClientID != "entered" || configured.Registered || !configured.PostsSecret {
		t.Fatalf("with a configured client: %+v, %v", configured, configuredErr)
	}

	document, documentErr := client.Registration(t.Context(), found, vault.Registration{}, callback, "https://gateway.example/oauth/client.json")
	if documentErr != nil || document.ClientID != "https://gateway.example/oauth/client.json" || document.ClientSecret != "" {
		t.Fatalf("with a metadata document: %+v, %v", document, documentErr)
	}

	_, noneErr := client.Registration(t.Context(), found, vault.Registration{}, callback, "")
	if noneErr == nil || !strings.Contains(noneErr.Display(), callback) {
		t.Fatalf("without any way to register: %v, want advice that names the redirect address", noneErr)
	}
}
