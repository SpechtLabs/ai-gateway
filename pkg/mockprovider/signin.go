package mockprovider

import (
	"cmp"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"html/template"
	"net/http"
	"net/url"
	"strings"
)

// grant is a sign-in whose tokens have not been fetched yet, or can be
// renewed.
type grant struct {
	who      person
	clientID string
	nonce    string

	// redirect and challenge are checked when a code is exchanged.
	redirect, challenge string

	// renews is set for refresh tokens.
	renews bool
}

const signInPage = `<!doctype html>
<html lang="en"><meta charset="utf-8"><title>Mock sign-in</title>
<body style="font: 16px system-ui; max-width: 24rem; margin: 4rem auto">
<h1>Mock sign-in</h1>
<form action="/authorize">
{{range $name, $values := .}}{{range $values}}<input type="hidden" name="{{$name}}" value="{{.}}">
{{end}}{{end}}<p><label>User<br><input name="login_hint" value="local" required autofocus></label></p>
<p><label>Name<br><input name="name"></label></p>
<p><label>Groups, separated by commas<br><input name="groups"></label></p>
<p><button>Sign in</button></p>
</form></body></html>
`

// authorize signs in the person named by `login_hint` or `user`. Without a
// name, a browser gets a page to fill in, and a script becomes "local".
func (issuer *issuer) authorize(writer http.ResponseWriter, request *http.Request) {
	query := request.URL.Query()

	target, parseErr := url.Parse(query.Get("redirect_uri"))
	if parseErr != nil || (target.Hostname() != "localhost" && target.Hostname() != "127.0.0.1") {
		http.Error(writer, "redirect_uri has to be on localhost", http.StatusBadRequest)

		return
	}

	if challenge := query.Get("code_challenge"); challenge != "" && query.Get("code_challenge_method") != "S256" {
		http.Error(writer, "code_challenge_method has to be S256", http.StatusBadRequest)

		return
	}

	if cmp.Or(query.Get("user"), query.Get("login_hint")) == "" && strings.Contains(request.Header.Get("Accept"), "text/html") {
		for _, name := range []string{"user", "login_hint", "name", "groups"} {
			query.Del(name)
		}

		writer.Header().Set("Content-Type", "text/html; charset=utf-8")

		_ = template.Must(template.New("page").Parse(signInPage)).Execute(writer, query)

		return
	}

	code := issuer.grant(grant{
		who: personFrom(query), clientID: cmp.Or(query.Get("client_id"), Audience), nonce: query.Get("nonce"),
		redirect: query.Get("redirect_uri"), challenge: query.Get("code_challenge"),
	})

	answer := target.Query()
	answer.Set("code", code)
	answer.Set("state", query.Get("state"))
	target.RawQuery = answer.Encode()
	http.Redirect(writer, request, target.String(), http.StatusFound)
}

// exchange takes a code or a refresh token. Like tsidp, it accepts each only
// once, even if the rest of the request is wrong.
func (issuer *issuer) exchange(writer http.ResponseWriter, request *http.Request) {
	if request.FormValue("grant_type") == deviceGrant {
		issuer.deviceExchange(writer, request)

		return
	}

	renews := request.FormValue("refresh_token") != ""
	given := cmp.Or(request.FormValue("refresh_token"), request.FormValue("code"))

	issuer.mutex.Lock()
	granted, known := issuer.grants[given]
	delete(issuer.grants, given)
	issuer.mutex.Unlock()

	if !known || granted.renews != renews || (!renews && !granted.matches(request)) {
		writeJSON(writer, http.StatusBadRequest, map[string]string{"error": "invalid_grant"})

		return
	}

	issuer.hand(writer, granted)
}

// hand writes the tokens of a sign-in.
func (issuer *issuer) hand(writer http.ResponseWriter, granted grant) {
	extra := map[string]any{}
	if granted.nonce != "" {
		extra["nonce"] = granted.nonce
	}

	accessToken, accessErr := issuer.sign(granted.who, Audience, nil)
	idToken, idErr := issuer.sign(granted.who, granted.clientID, extra)

	if accessErr != nil || idErr != nil {
		http.Error(writer, "the token could not be signed", http.StatusInternalServerError)

		return
	}

	writeJSON(writer, http.StatusOK, map[string]any{
		"access_token": accessToken, "id_token": idToken,
		"refresh_token": issuer.grant(grant{who: granted.who, clientID: granted.clientID, renews: true}),
		"token_type":    "Bearer", "expires_in": int(tokenLifetime.Seconds()),
	})
}

// matches checks the redirect address and the PKCE verifier against the
// sign-in.
func (grant grant) matches(request *http.Request) bool {
	if redirect := request.FormValue("redirect_uri"); redirect != "" && redirect != grant.redirect {
		return false
	}

	if grant.challenge == "" {
		return true
	}

	hash := sha256.Sum256([]byte(request.FormValue("code_verifier")))

	return base64.RawURLEncoding.EncodeToString(hash[:]) == grant.challenge
}

// grant returns a code for one use.
func (issuer *issuer) grant(granted grant) string {
	issuer.mutex.Lock()
	defer issuer.mutex.Unlock()

	code := rand.Text()
	issuer.grants[code] = granted

	return code
}
