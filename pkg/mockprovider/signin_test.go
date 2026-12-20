package mockprovider_test

import (
	"encoding/json"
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

// A program without a browser asks for a code, waits while nobody has typed
// it, and gets its tokens once someone has. A code works once.
func TestDeviceSignIn(t *testing.T) {
	t.Parallel()

	world := start(t)

	provider, discoverErr := oidc.NewProvider(t.Context(), world.address)
	if discoverErr != nil {
		t.Fatal(discoverErr)
	}

	app := oauth2.Config{ClientID: "cli", Endpoint: provider.Endpoint(), Scopes: []string{"openid"}}

	code, codeErr := app.DeviceAuth(t.Context())
	if codeErr != nil {
		t.Fatal(codeErr)
	}

	same(t, code.VerificationURI, world.address+"/device")
	same(t, code.VerificationURIComplete, world.address+"/device?user_code="+code.UserCode)

	ask := func() (int, string) {
		t.Helper()

		form := url.Values{"grant_type": {"urn:ietf:params:oauth:grant-type:device_code"}, "device_code": {code.DeviceCode}, "client_id": {"cli"}}

		request, requestErr := http.NewRequestWithContext(t.Context(), http.MethodPost, world.address+"/token", strings.NewReader(form.Encode()))
		if requestErr != nil {
			t.Fatal(requestErr)
		}

		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")

		response, sendErr := http.DefaultClient.Do(request)
		if sendErr != nil {
			t.Fatal(sendErr)
		}
		defer func() { _ = response.Body.Close() }()

		var answer struct {
			Error   string `json:"error"`
			IDToken string `json:"id_token"`
		}
		_ = json.NewDecoder(response.Body).Decode(&answer)

		return response.StatusCode, answer.Error + answer.IDToken
	}

	if status, problem := ask(); status != http.StatusBadRequest || problem != "authorization_pending" {
		t.Fatalf("before the person signed in: %d %s", status, problem)
	}

	for _, attempt := range []struct {
		code string
		want int
	}{{code: "WRNG-CODE", want: http.StatusNotFound}, {code: strings.ToLower(code.UserCode), want: http.StatusOK}} {
		request, requestErr := http.NewRequestWithContext(t.Context(), http.MethodGet, world.address+"/device?user=eva&groups=sales&user_code="+attempt.code, http.NoBody)
		if requestErr != nil {
			t.Fatal(requestErr)
		}

		response, sendErr := http.DefaultClient.Do(request)
		if sendErr != nil {
			t.Fatal(sendErr)
		}

		_ = response.Body.Close()

		if response.StatusCode != attempt.want {
			t.Errorf("typing %s: status %d, want %d", attempt.code, response.StatusCode, attempt.want)
		}
	}

	status, token := ask()
	if status != http.StatusOK || strings.Count(token, ".") != 2 {
		t.Fatalf("after the person signed in: %d", status)
	}

	if status, problem := ask(); status != http.StatusBadRequest || problem != "expired_token" {
		t.Errorf("the code worked twice: %d %s", status, problem)
	}
}
