package mock

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Issuer is a small OAuth authorization server for a protected fake MCP
// server. It registers any client, asks nobody for a password, and is as
// strict about refresh tokens as the strict real ones: every use gives a
// new one, and an old one that comes back ends the sign-in.
//
// Its consent page has two links, Allow and Deny. A test follows the first
// by adding `decision=allow` to the address of the page.
type Issuer struct {
	lifetime time.Duration
	browser  string

	mutex    sync.Mutex
	named    string
	strict   bool
	next     int
	clients  map[string]string
	codes    map[string]pending
	families map[string]*family
	access   map[string]string
	refresh  map[string]string
	revoked  int
	requests []string
}

type pending struct {
	client, redirect, challenge, subject, scope string
}

// problemField is where OAuth names what went wrong.
const problemField = "error"

// family is one consent and the tokens that came from it.
type family struct {
	client, subject, scope string
	refresh, access        string
	ended                  bool
}

// IssuerOption changes how an issuer is built.
type IssuerOption func(*Issuer)

// WithLifetime is how long an access token lasts. The default is an hour.
func WithLifetime(lifetime time.Duration) IssuerOption {
	return func(issuer *Issuer) { issuer.lifetime = lifetime }
}

// WithBrowserURL is the address under which a browser reaches the issuer,
// if that is another one than the gateway uses. The consent page is named
// with it.
func WithBrowserURL(address string) IssuerOption {
	return func(issuer *Issuer) { issuer.browser = strings.TrimRight(address, "/") }
}

// NewIssuer returns an authorization server.
func NewIssuer(options ...IssuerOption) *Issuer {
	issuer := &Issuer{
		lifetime: time.Hour, clients: map[string]string{}, codes: map[string]pending{},
		families: map[string]*family{}, access: map[string]string{}, refresh: map[string]string{},
	}

	for _, option := range options {
		option(issuer)
	}

	return issuer
}

// Register mounts the issuer: its metadata at the well-known place, and
// its endpoints below `/oauth/`.
func (issuer *Issuer) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /.well-known/oauth-authorization-server", issuer.metadata)
	mux.HandleFunc("POST /oauth/register", issuer.register)
	mux.HandleFunc("GET /oauth/authorize", issuer.authorize)
	mux.HandleFunc("POST /oauth/token", issuer.token)
	mux.HandleFunc("POST /oauth/revoke", issuer.revoke)
}

// Valid returns who an access token belongs to, and whether it is good.
func (issuer *Issuer) Valid(token string) (string, bool) {
	issuer.mutex.Lock()
	defer issuer.mutex.Unlock()

	owner, known := issuer.families[issuer.access[token]]
	if !known || owner.ended || owner.access != token {
		return "", false
	}

	return owner.subject, true
}

// Expire makes every access token invalid, as if its time had passed. The
// refresh tokens stay.
func (issuer *Issuer) Expire() {
	issuer.mutex.Lock()
	defer issuer.mutex.Unlock()

	for _, owner := range issuer.families {
		owner.access = ""
	}
}

// End takes every sign-in away, as a person does who removes the app at
// the server.
func (issuer *Issuer) End() {
	issuer.mutex.Lock()
	defer issuer.mutex.Unlock()

	for _, owner := range issuer.families {
		owner.ended = true
	}
}

// Forget makes the issuer forget every client, as an authorization server
// does that deletes registrations nobody used for a while. A client has to
// register again.
func (issuer *Issuer) Forget() {
	issuer.mutex.Lock()
	defer issuer.mutex.Unlock()

	issuer.strict, issuer.clients = true, map[string]string{}
}

func (issuer *Issuer) forgetful() bool {
	issuer.mutex.Lock()
	defer issuer.mutex.Unlock()

	return issuer.strict
}

// knows reports whether a client may ask for tokens.
func (issuer *Issuer) knows(client string) bool {
	issuer.mutex.Lock()
	defer issuer.mutex.Unlock()

	_, registered := issuer.clients[client]

	return registered || !issuer.strict
}

// Requests returns the grant types the token endpoint was asked for, in
// order, and Revoked how many sign-ins were revoked.
func (issuer *Issuer) Requests() []string {
	issuer.mutex.Lock()
	defer issuer.mutex.Unlock()

	return append([]string{}, issuer.requests...)
}

// Revoked returns how many sign-ins clients have revoked.
func (issuer *Issuer) Revoked() int {
	issuer.mutex.Lock()
	defer issuer.mutex.Unlock()

	return issuer.revoked
}

func origin(request *http.Request) string {
	scheme := "http"
	if request.TLS != nil {
		scheme = "https"
	}

	return scheme + "://" + request.Host
}

func (issuer *Issuer) metadata(writer http.ResponseWriter, request *http.Request) {
	base := origin(request)

	issuer.mutex.Lock()
	if issuer.named == "" {
		issuer.named = base
	}
	issuer.mutex.Unlock()

	writeJSON(writer, http.StatusOK, map[string]any{
		"issuer": base, "authorization_endpoint": firstOf(issuer.browser, base) + "/oauth/authorize",
		"token_endpoint": base + "/oauth/token", "registration_endpoint": base + "/oauth/register",
		"revocation_endpoint": base + "/oauth/revoke", "code_challenge_methods_supported": []string{"S256"},
		"token_endpoint_auth_methods_supported":          []string{"client_secret_basic", "none"},
		"authorization_response_iss_parameter_supported": true, "scopes_supported": []string{"read", "write"},
	})
}

// name returns what the issuer calls itself in an answer to the browser.
// A real one has one name. This one is reached under several, so it keeps
// the one its metadata was first read under, which is the gateway's.
func (issuer *Issuer) name(fallback string) string {
	issuer.mutex.Lock()
	defer issuer.mutex.Unlock()

	return firstOf(issuer.named, fallback)
}

func firstOf(preferred, fallback string) string {
	if preferred != "" {
		return preferred
	}

	return fallback
}

// clientOf names the client of a redirect address. The name follows from
// the address, so a gateway that registered before this process started
// is still known, as it would be at an authorization server with a
// database.
func clientOf(redirect string) string {
	sum := sha256.Sum256([]byte(redirect))

	return "client-" + hex.EncodeToString(sum[:6])
}

func (issuer *Issuer) register(writer http.ResponseWriter, request *http.Request) {
	var asked struct {
		Redirects []string `json:"redirect_uris"`
	}

	if decodeErr := json.NewDecoder(http.MaxBytesReader(writer, request.Body, 1<<16)).Decode(&asked); decodeErr != nil || len(asked.Redirects) != 1 {
		writeJSON(writer, http.StatusBadRequest, map[string]string{problemField: "invalid_client_metadata"})

		return
	}

	client := clientOf(asked.Redirects[0])

	issuer.mutex.Lock()
	issuer.clients[client] = asked.Redirects[0]
	issuer.mutex.Unlock()

	writeJSON(writer, http.StatusCreated, map[string]any{
		"client_id": client, "client_secret": "secret-of-" + client, "token_endpoint_auth_method": "client_secret_basic",
	})
}

// authorize is the consent page, and with a decision its result.
func (issuer *Issuer) authorize(writer http.ResponseWriter, request *http.Request) {
	query := request.URL.Query()
	client, redirect := query.Get("client_id"), query.Get("redirect_uri")

	issuer.mutex.Lock()
	registered, known := issuer.clients[client]
	issuer.mutex.Unlock()

	if !known && !issuer.forgetful() && client == clientOf(redirect) {
		registered, known = redirect, true
	}

	// A wrong redirect address is never redirected to.
	if !known || registered != redirect || query.Get("code_challenge_method") != "S256" || query.Get("code_challenge") == "" {
		http.Error(writer, "This client, its redirect address or its PKCE challenge is not usable.", http.StatusBadRequest)

		return
	}

	target, _ := url.Parse(redirect)
	answer := url.Values{"state": {query.Get("state")}, "iss": {issuer.name(origin(request))}}

	switch query.Get("decision") {
	case "allow":
		issuer.mutex.Lock()
		issuer.next++
		code := fmt.Sprintf("code-%d", issuer.next)
		issuer.codes[code] = pending{
			client: client, redirect: redirect, challenge: query.Get("code_challenge"),
			subject: firstOf(query.Get("as"), "octocat"), scope: query.Get("scope"),
		}
		issuer.mutex.Unlock()

		answer.Set("code", code)
	case "deny":
		answer.Set(problemField, "access_denied")
		answer.Set("error_description", "The person said no.")
	default:
		issuer.page(writer, request)

		return
	}

	target.RawQuery = answer.Encode()
	http.Redirect(writer, request, target.String(), http.StatusFound) //nolint:gosec // A fake for tests: it goes back to whatever address the test registered.
}

func (issuer *Issuer) page(writer http.ResponseWriter, request *http.Request) {
	link := func(decision string) string {
		query := request.URL.Query()
		query.Set("decision", decision)

		return html.EscapeString(request.URL.Path + "?" + query.Encode())
	}

	writer.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = fmt.Fprintf(writer, `<!doctype html><title>Fake MCP server</title>
<body style="font:16px/1.5 system-ui;max-width:32rem;margin:4rem auto;padding:0 1rem">
<h1>Fake MCP server</h1>
<p>The AI Gateway asks for access to this fake server as <b>octocat</b>, with the permissions <code>%s</code>.</p>
<p><a id="allow" href="%s">Allow</a> &nbsp; <a id="deny" href="%s">Deny</a></p>`,
		html.EscapeString(request.URL.Query().Get("scope")), link("allow"), link("deny"))
}

func (issuer *Issuer) token(writer http.ResponseWriter, request *http.Request) {
	if parseErr := request.ParseForm(); parseErr != nil {
		writeJSON(writer, http.StatusBadRequest, map[string]string{problemField: "invalid_request"})

		return
	}

	client, secret, basic := request.BasicAuth()
	if !basic || secret != "secret-of-"+client || !issuer.knows(client) {
		writeJSON(writer, http.StatusUnauthorized, map[string]string{problemField: "invalid_client"})

		return
	}

	issuer.mutex.Lock()
	defer issuer.mutex.Unlock()

	issuer.requests = append(issuer.requests, request.PostForm.Get("grant_type"))

	var owner *family

	switch request.PostForm.Get("grant_type") {
	case "authorization_code":
		owner = issuer.redeem(client, request.PostForm)
	case "refresh_token":
		owner = issuer.rotate(client, request.PostForm.Get("refresh_token"))
	}

	if owner == nil {
		writeJSON(writer, http.StatusBadRequest, map[string]string{problemField: "invalid_grant", "error_description": "This code or refresh token is not accepted."})

		return
	}

	writeJSON(writer, http.StatusOK, map[string]any{
		"access_token": owner.access, "refresh_token": owner.refresh, "token_type": "Bearer",
		"expires_in": int(issuer.lifetime.Seconds()), "scope": owner.scope,
	})
}

// redeem trades a code, once. The caller holds the lock.
func (issuer *Issuer) redeem(client string, form url.Values) *family {
	code := form.Get("code")
	asked, known := issuer.codes[code]
	delete(issuer.codes, code)

	digest := sha256.Sum256([]byte(form.Get("code_verifier")))
	if !known || asked.client != client || asked.redirect != form.Get("redirect_uri") || base64.RawURLEncoding.EncodeToString(digest[:]) != asked.challenge {
		return nil
	}

	issuer.next++
	name := fmt.Sprintf("family-%d", issuer.next)
	owner := &family{client: client, subject: asked.subject, scope: asked.scope}
	issuer.families[name] = owner
	issuer.issue(name, owner)

	return owner
}

// rotate trades a refresh token. One that was used before ends the whole
// sign-in. The caller holds the lock.
func (issuer *Issuer) rotate(client, token string) *family {
	name, known := issuer.refresh[token]
	owner := issuer.families[name]

	if !known || owner == nil || owner.ended || owner.client != client {
		return nil
	}

	if owner.refresh != token {
		owner.ended = true

		return nil
	}

	issuer.issue(name, owner)

	return owner
}

func (issuer *Issuer) issue(name string, owner *family) {
	issuer.next++
	owner.access = fmt.Sprintf("mcp-access-%s-%d", owner.subject, issuer.next)
	owner.refresh = fmt.Sprintf("mcp-refresh-%s-%d", owner.subject, issuer.next)
	issuer.access[owner.access], issuer.refresh[owner.refresh] = name, name
}

func (issuer *Issuer) revoke(writer http.ResponseWriter, request *http.Request) {
	_ = request.ParseForm()

	issuer.mutex.Lock()
	defer issuer.mutex.Unlock()

	token := request.PostForm.Get("token")
	if owner := issuer.families[firstOf(issuer.refresh[token], issuer.access[token])]; owner != nil && !owner.ended {
		owner.ended = true
		issuer.revoked++
	}

	writer.WriteHeader(http.StatusOK)
}

// Protect puts the issuer in front of a fake MCP server: a request needs
// one of its access tokens, and one without is told where to sign in. The
// path is the one the server is mounted at.
func (issuer *Issuer) Protect(mux *http.ServeMux, path string, server http.Handler) {
	mux.HandleFunc("GET /.well-known/oauth-protected-resource"+path, func(writer http.ResponseWriter, request *http.Request) {
		writeJSON(writer, http.StatusOK, map[string]any{
			"resource": origin(request) + path, "authorization_servers": []string{origin(request)}, "scopes_supported": []string{"read"},
		})
	})

	mux.HandleFunc(path, func(writer http.ResponseWriter, request *http.Request) {
		token, _ := strings.CutPrefix(request.Header.Get("Authorization"), "Bearer ")
		if _, valid := issuer.Valid(token); !valid {
			writer.Header().Set("WWW-Authenticate", `Bearer resource_metadata="`+origin(request)+`/.well-known/oauth-protected-resource`+path+`", scope="read"`)
			writer.WriteHeader(http.StatusUnauthorized)

			return
		}

		server.ServeHTTP(writer, request)
	})
}

func writeJSON(writer http.ResponseWriter, status int, value any) {
	encoded, _ := json.Marshal(value)

	writer.Header().Set("Content-Type", "application/json")
	writer.WriteHeader(status)
	_, _ = writer.Write(encoded)
}
