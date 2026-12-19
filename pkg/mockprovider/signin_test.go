package mockprovider_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

func TestWebSignIn(t *testing.T) {
	t.Parallel()

	world := start(t)

	provider, discoverErr := oidc.NewProvider(t.Context(), world.address)
	if discoverErr != nil {
		t.Fatal(discoverErr)
	}

	app := oauth2.Config{ClientID: "web", Endpoint: provider.Endpoint(), RedirectURL: "http://localhost:1/callback?x=1", Scopes: []string{"openid"}}
	verifier := oauth2.GenerateVerifier()
	browser := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

	// signIn returns the code and the state.
	signIn := func() url.Values {
		t.Helper()

		address := app.AuthCodeURL("state", oauth2.S256ChallengeOption(verifier), oidc.Nonce("once"),
			oauth2.SetAuthURLParam("login_hint", "eva"), oauth2.SetAuthURLParam("name", "Eva"), oauth2.SetAuthURLParam("groups", "admins,sales"))

		request, requestErr := http.NewRequestWithContext(t.Context(), http.MethodGet, address, http.NoBody)
		if requestErr != nil {
			t.Fatal(requestErr)
		}

		request.Header.Set("Accept", "text/html")

		response, sendErr := browser.Do(request)
		if sendErr != nil {
			t.Fatal(sendErr)
		}
		defer func() { _ = response.Body.Close() }()

		target, targetErr := response.Location()
		if targetErr != nil {
			t.Fatal(targetErr)
		}

		return target.Query()
	}

	answer := signIn()
	same(t, answer.Get("state")+answer.Get("x"), "state1")

	token, exchangeErr := app.Exchange(t.Context(), answer.Get("code"), oauth2.VerifierOption(verifier))
	if exchangeErr != nil {
		t.Fatal(exchangeErr)
	}

	raw, _ := token.Extra("id_token").(string)

	verified, verifyErr := provider.Verifier(&oidc.Config{ClientID: "web"}).Verify(t.Context(), raw)
	if verifyErr != nil {
		t.Fatal(verifyErr)
	}

	var claims struct {
		Name  string   `json:"name"`
		Roles []string `json:"roles"`
	}
	if claimsErr := verified.Claims(&claims); claimsErr != nil {
		t.Fatal(claimsErr)
	}

	same(t, verified.Nonce+" "+verified.Subject+" "+claims.Name+" "+strings.Join(claims.Roles, ","), "once eva Eva admins,sales")

	if _, againErr := app.Exchange(t.Context(), answer.Get("code"), oauth2.VerifierOption(verifier)); againErr == nil {
		t.Error("a code worked twice")
	}

	if _, wrongErr := app.Exchange(t.Context(), signIn().Get("code"), oauth2.VerifierOption("wrong")); wrongErr == nil {
		t.Error("a wrong verifier worked")
	}
}

func TestSignInPage(t *testing.T) {
	t.Parallel()

	world := start(t)

	request, requestErr := http.NewRequestWithContext(t.Context(), http.MethodGet,
		world.address+"/authorize?redirect_uri=http://localhost:1/&state=%22%3E%3Cscript%3E", http.NoBody)
	if requestErr != nil {
		t.Fatal(requestErr)
	}

	request.Header.Set("Accept", "text/html")

	response, sendErr := http.DefaultClient.Do(request)
	if sendErr != nil {
		t.Fatal(sendErr)
	}
	defer func() { _ = response.Body.Close() }()

	page := make([]byte, 4096)
	length, _ := response.Body.Read(page)

	if text := string(page[:length]); !strings.Contains(text, "<form") || strings.Contains(text, "<script>") {
		t.Errorf("page %s", text)
	}
}
