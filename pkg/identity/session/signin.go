package session

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	humane "github.com/sierrasoftworks/humane-errors-go"
	"go.uber.org/zap"
	"golang.org/x/oauth2"

	"github.com/spechtlabs/ai-gateway/pkg/identity"
)

const (
	// signInTimeout is how long a person may take at the issuer.
	signInTimeout = 10 * time.Minute

	// requestTimeout bounds every request to the issuer.
	requestTimeout = 15 * time.Second

	// maxReturn is the longest path kept to come back to. Anybody can start
	// a sign-in, and each one is stored for signInTimeout.
	maxReturn = 2048

	// assertionType is the fixed name of signed tokens as client
	// credentials, from RFC 7523.
	assertionType = "urn:ietf:params:oauth:client-assertion-type:jwt-bearer"

	// CSRFHeader has to be on every change a browser asks for. Other sites
	// can't set it.
	CSRFHeader = "X-Aigw-Csrf"
)

// signIn is a sign-in that has started.
type signIn struct {
	Browser  string `json:"browser"`
	Nonce    string `json:"nonce"`
	Verifier string `json:"verifier"`
	Return   string `json:"return"`
}

// Register adds the sign-in routes to the mux.
func (manager *Manager) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /auth/login", manager.login)
	mux.HandleFunc("GET /auth/callback", manager.callback)
	mux.HandleFunc("POST /auth/logout", manager.logout)
}

// login sends the browser to the issuer.
func (manager *Manager) login(writer http.ResponseWriter, request *http.Request) {
	ctx := issuerContext(request.Context())

	app, appErr := manager.app(ctx)
	if appErr != nil {
		manager.fail(writer, request, http.StatusServiceUnavailable, appErr)

		return
	}

	// A browser can start several sign-ins at once, for example when some
	// requests find the session expired. They share the cookie.
	browser := ""
	if cookie, cookieErr := request.Cookie(manager.cookieName(signInCookie)); cookieErr == nil {
		browser = cookie.Value
	}

	browser = cmp.Or(browser, rand.Text())
	state, started := rand.Text(), signIn{
		Browser: hash(browser), Nonce: rand.Text(), Verifier: oauth2.GenerateVerifier(), Return: localPath(manager.prefix(), request.URL.Query().Get("return")),
	}

	if writeErr := manager.write(ctx, signInKey(state), started, signInTimeout); writeErr != nil {
		manager.fail(writer, request, http.StatusServiceUnavailable, writeErr)

		return
	}

	manager.setCookie(writer, signInCookie, browser, signInTimeout)
	redirect(writer, request, app.AuthCodeURL(state, oidc.Nonce(started.Nonce), oauth2.S256ChallengeOption(started.Verifier)))
}

// callback takes the person back from the issuer and starts a session. The
// session always has a new ID, so an ID someone planted is worthless.
func (manager *Manager) callback(writer http.ResponseWriter, request *http.Request) {
	ctx := issuerContext(request.Context())

	started, startErr := manager.started(ctx, request)
	if startErr != nil {
		manager.fail(writer, request, http.StatusBadRequest, startErr)

		return
	}

	principal, exchangeErr := manager.exchange(ctx, request.URL.Query().Get("code"), started)
	if exchangeErr != nil {
		manager.fail(writer, request, http.StatusForbidden, exchangeErr)

		return
	}

	if old, cookieErr := request.Cookie(manager.cookieName(sessionCookie)); cookieErr == nil {
		if endErr := manager.end(ctx, old.Value); endErr != nil {
			manager.fail(writer, request, http.StatusServiceUnavailable, endErr)

			return
		}
	}

	identifier, sessionErr := manager.start(ctx, principal)
	if sessionErr != nil {
		manager.fail(writer, request, http.StatusServiceUnavailable, sessionErr)

		return
	}

	manager.signedIn(ctx, principal, manager.clock())
	manager.setCookie(writer, sessionCookie, identifier, manager.lifetime)
	redirect(writer, request, started.Return)
}

// started finds the sign-in the issuer's answer belongs to. It works once,
// and only in the browser that started it.
func (manager *Manager) started(ctx context.Context, request *http.Request) (signIn, humane.Error) {
	var started signIn

	query := request.URL.Query()
	advice := "Open the gateway again and sign in."

	if readErr := manager.read(ctx, signInKey(query.Get("state")), true, &started); readErr != nil {
		return signIn{}, humane.Wrap(readErr, "This sign-in has expired or was already used.", advice)
	}

	cookie, cookieErr := request.Cookie(manager.cookieName(signInCookie))
	if cookieErr != nil || subtle.ConstantTimeCompare([]byte(hash(cookie.Value)), []byte(started.Browser)) != 1 {
		return signIn{}, humane.New("This sign-in was started in another browser.", advice)
	}

	if query.Get("code") == "" {
		return signIn{}, humane.New(fmt.Sprintf("The issuer refused the sign-in: %q.", query.Get("error")),
			"Ask an administrator whether you are assigned to this application.", advice)
	}

	return started, nil
}

// exchange turns the code into a verified person.
func (manager *Manager) exchange(ctx context.Context, code string, started signIn) (identity.Principal, humane.Error) {
	nobody := identity.Principal{}

	app, appErr := manager.app(ctx)
	if appErr != nil {
		return nobody, appErr
	}

	credential, credentialErr := manager.credential(ctx)
	if credentialErr != nil {
		return nobody, humane.Wrap(credentialErr, "The gateway can't prove itself to the sign-in service.", "Check `auth.login.clientSecret`.")
	}

	app.ClientSecret = credential.Secret
	options := []oauth2.AuthCodeOption{oauth2.VerifierOption(started.Verifier)}

	// Without a secret there is nothing to send in a header, and finding
	// that out by trying could use up the code.
	if credential.Secret == "" {
		app.Endpoint.AuthStyle = oauth2.AuthStyleInParams
	}

	if credential.Assertion != "" {
		options = append(options, oauth2.SetAuthURLParam("client_assertion_type", assertionType), oauth2.SetAuthURLParam("client_assertion", credential.Assertion))
	}

	tokens, exchangeErr := app.Exchange(ctx, code, options...)
	if exchangeErr != nil {
		return nobody, humane.Wrap(exchangeErr, "The sign-in service didn't hand out a token.", "Try again. If it stays like this, check the client ID and its credential.")
	}

	token, _ := tokens.Extra("id_token").(string)

	principal, verifyErr := manager.verifier.Verify(ctx, token)
	if verifyErr != nil {
		return nobody, humane.Wrap(verifyErr, "The sign-in service sent a token that isn't accepted here.", verifyErr.Advice()...)
	}

	// The verifier accepts every issuer and audience of the configuration.
	// Here it has to be the answer to this very sign-in.
	if claimErr := manager.checkClaims(token, started.Nonce); claimErr != nil || principal.Issuer != manager.settings.Name {
		return nobody, humane.New("The sign-in service sent a token for something else.", "Open the gateway again and sign in.")
	}

	// Someone whose account is disabled gets no session. The session keeps
	// what the token said, and the directory is asked again at every use.
	if _, applyErr := manager.apply(principal); applyErr != nil {
		return nobody, applyErr
	}

	return principal, nil
}

// checkClaims reads claims of a token whose signature was verified already.
func (manager *Manager) checkClaims(token, nonce string) humane.Error {
	var claims struct {
		Nonce    string          `json:"nonce"`
		Audience json.RawMessage `json:"aud"`
	}

	refused := humane.New("The token has the wrong nonce or audience.", "Sign in again.")

	payload, decodeErr := base64.RawURLEncoding.DecodeString(strings.Split(token+"..", ".")[1])
	if decodeErr != nil || json.Unmarshal(payload, &claims) != nil {
		return refused
	}

	// One audience can be a text instead of a list.
	var audiences []string
	if json.Unmarshal(claims.Audience, &audiences) != nil {
		audiences = make([]string, 1)
		if json.Unmarshal(claims.Audience, &audiences[0]) != nil {
			return refused
		}
	}

	if nonce == "" || subtle.ConstantTimeCompare([]byte(claims.Nonce), []byte(nonce)) != 1 || !slices.Contains(audiences, manager.settings.ClientID) {
		return refused
	}

	return nil
}

// logout ends the session. The header keeps other sites from signing people
// out.
func (manager *Manager) logout(writer http.ResponseWriter, request *http.Request) {
	if request.Header.Get(CSRFHeader) != "1" {
		manager.fail(writer, request, http.StatusForbidden, humane.New("The "+CSRFHeader+" header is missing.", "Send `"+CSRFHeader+": 1`."))

		return
	}

	if cookie, cookieErr := request.Cookie(manager.cookieName(sessionCookie)); cookieErr == nil {
		if endErr := manager.end(request.Context(), cookie.Value); endErr != nil {
			manager.fail(writer, request, http.StatusServiceUnavailable, endErr)

			return
		}
	}

	manager.setCookie(writer, sessionCookie, "", 0)
	writer.Header().Set("Cache-Control", "no-store")
	writer.WriteHeader(http.StatusNoContent)
}

// app returns the OAuth client. The issuer is asked for its addresses once.
func (manager *Manager) app(ctx context.Context) (*oauth2.Config, humane.Error) {
	manager.mutex.Lock()
	defer manager.mutex.Unlock()

	if manager.provider == nil {
		provider, discoverErr := oidc.NewProvider(ctx, manager.settings.Issuer)
		if discoverErr != nil {
			return nil, humane.Wrap(discoverErr, "The sign-in service can't be reached.", "Try again in a few seconds.", "Tell an administrator if it stays like this.")
		}

		manager.provider = provider
	}

	return &oauth2.Config{
		ClientID: manager.settings.ClientID, Endpoint: manager.provider.Endpoint(), RedirectURL: manager.callbackURL(), Scopes: manager.settings.Scopes,
	}, nil
}

// fail shows a problem as plain text, since a person looks at it.
func (manager *Manager) fail(writer http.ResponseWriter, request *http.Request, status int, problem humane.Error) {
	// The causes name addresses and claims, never codes or tokens.
	manager.logger.Ctx(request.Context()).Warn("sign-in failed", zap.Int("status", status), zap.String("problem", problem.Error()))
	writer.Header().Set("Cache-Control", "no-store")
	writer.Header().Set("X-Content-Type-Options", "nosniff")
	http.Error(writer, strings.Join(append([]string{problem.Error()}, problem.Advice()...), "\n"), status)
}

func redirect(writer http.ResponseWriter, request *http.Request, target string) {
	writer.Header().Set("Cache-Control", "no-store")
	http.Redirect(writer, request, target, http.StatusSeeOther)
}

// localPath returns the path to go to after the sign-in. Browsers read `//`
// and `/\` as another host, and drop control characters first. A path that is
// too long to keep is dropped, and the person starts at the first page. So is
// one outside the prefix, which belongs to something else on this address.
func localPath(prefix, wanted string) string {
	start := prefix + "/"
	if len(wanted) > maxReturn {
		return start
	}

	parsed, parseErr := url.Parse(wanted)

	unsafe := strings.ContainsFunc(wanted, func(char rune) bool { return char <= ' ' || char == '\\' || char == 0x7f })
	if parseErr != nil || unsafe || parsed.IsAbs() || parsed.Host != "" || !strings.HasPrefix(path.Clean(parsed.Path)+"/", start) || !strings.HasPrefix(wanted, start) || strings.HasPrefix(wanted, "//") {
		return start
	}

	return wanted
}

// issuerContext bounds every request the OIDC and OAuth libraries make.
func issuerContext(ctx context.Context) context.Context {
	return oidc.ClientContext(ctx, &http.Client{Timeout: requestTimeout})
}
