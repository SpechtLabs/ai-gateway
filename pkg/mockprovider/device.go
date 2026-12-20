package mockprovider

import (
	"cmp"
	"crypto/rand"
	"html/template"
	"net/http"
	"strings"
	"time"
)

const (
	// deviceGrant is the grant type of RFC 8628.
	deviceGrant = "urn:ietf:params:oauth:grant-type:device_code"

	// deviceLifetime is how long a code can be used.
	deviceLifetime = 10 * time.Minute

	// deviceInterval is how many seconds a program waits between questions.
	// It is the least the standard allows, so that tests are quick.
	deviceInterval = 1

	// userCodeLength is the length of the code a person types, without
	// the dash in its middle.
	userCodeLength = 8
)

// device is a sign-in that a person finishes on another device.
type device struct {
	clientID string
	userCode string
	expires  time.Time

	// who is set once the person has signed in, and refused once they said
	// no.
	who     *person
	refused bool
}

const devicePage = `<!doctype html>
<html lang="en"><meta charset="utf-8"><title>Mock sign-in with a code</title>
<body style="font: 16px system-ui; max-width: 24rem; margin: 4rem auto">
<h1>Mock sign-in with a code</h1>
<form action="/device">
<p><label>Code<br><input name="user_code" value="{{.}}" required></label></p>
<p><label>User<br><input name="user" value="local" required autofocus></label></p>
<p><label>Name<br><input name="name"></label></p>
<p><label>Groups, separated by commas<br><input name="groups"></label></p>
<p><button>Sign in</button> <button name="deny" value="1">Refuse</button></p>
</form></body></html>
`

// deviceCode starts a sign-in on another device: it hands out the code the
// program asks with and the code the person types.
func (issuer *issuer) deviceCode(writer http.ResponseWriter, request *http.Request) {
	letters := strings.ToUpper(rand.Text()[:userCodeLength])
	started := &device{
		clientID: cmp.Or(request.FormValue("client_id"), Audience),
		userCode: letters[:userCodeLength/2] + "-" + letters[userCodeLength/2:],
		expires:  time.Now().Add(deviceLifetime),
	}
	code := rand.Text()

	issuer.mutex.Lock()
	issuer.devices[code] = started
	issuer.mutex.Unlock()

	writeJSON(writer, http.StatusOK, map[string]any{
		"device_code": code, "user_code": started.userCode,
		"verification_uri":          issuer.address + "/device",
		"verification_uri_complete": issuer.address + "/device?user_code=" + started.userCode,
		"expires_in":                int(deviceLifetime.Seconds()), "interval": deviceInterval,
	})
}

// deviceApprove is the page a person opens on the other device. A browser
// that names no user gets a form; a script signs in at once, as "local"
// unless it says who, and refuses with `deny=1`:
//
//	curl 'localhost:9000/device?user_code=ABCD-EFGH&user=eva'
func (issuer *issuer) deviceApprove(writer http.ResponseWriter, request *http.Request) {
	query := request.URL.Query()
	typed := strings.ToUpper(strings.TrimSpace(query.Get("user_code")))
	fromBrowser := strings.Contains(request.Header.Get("Accept"), "text/html")

	if fromBrowser && (typed == "" || cmp.Or(query.Get("user"), query.Get("login_hint")) == "") {
		writer.Header().Set("Content-Type", "text/html; charset=utf-8")

		_ = template.Must(template.New("page").Parse(devicePage)).Execute(writer, typed)

		return
	}

	issuer.mutex.Lock()
	defer issuer.mutex.Unlock()

	for _, started := range issuer.devices {
		if started.userCode != typed || time.Now().After(started.expires) {
			continue
		}

		who := personFrom(query)
		started.who, started.refused = &who, query.Get("deny") != ""

		_, _ = writer.Write([]byte("You can close this window and go back to the terminal.\n"))

		return
	}

	http.Error(writer, "this code is unknown or has run out", http.StatusNotFound)
}

// deviceExchange answers the program that waits: not yet, no, or the
// tokens. A code hands out tokens once.
func (issuer *issuer) deviceExchange(writer http.ResponseWriter, request *http.Request) {
	code := request.FormValue("device_code")

	issuer.mutex.Lock()
	started, known := issuer.devices[code]

	state, granted := "", grant{}

	switch {
	case !known || time.Now().After(started.expires):
		state = "expired_token"
	case started.refused:
		state = "access_denied"
	case started.who == nil:
		state = "authorization_pending"
	}

	if state == "" {
		granted = grant{who: *started.who, clientID: started.clientID}
	}

	// A refusal stays, because a client that tries a second way to
	// authenticate asks twice and has to hear the same answer.
	if state == "" || state == "expired_token" {
		delete(issuer.devices, code)
	}
	issuer.mutex.Unlock()

	if state != "" {
		writeJSON(writer, http.StatusBadRequest, map[string]string{"error": state})

		return
	}

	issuer.hand(writer, granted)
}
