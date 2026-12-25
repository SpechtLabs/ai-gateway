package mock

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-jose/go-jose/v4"
)

const (
	// keysEvery is how often a server that trusts the gateway asks for
	// its keys at most.
	keysEvery = time.Second

	// keysTimeout bounds one such request.
	keysTimeout = 5 * time.Second

	exchangedPrefix = "exchanged."
)

// trusting lets through what carries a token the gateway signed.
type trusting struct {
	keysURL  string
	audience string
	next     http.Handler

	mutex sync.Mutex
	keys  jose.JSONWebKeySet
	asked time.Time
}

// Signed is a server behind `auth: signed`: it lets a request through if
// its bearer token verifies against the keys at keysURL, names the
// audience and has not ended. Everything else gets a 401. The keys are
// read again when a token names one that is not among them, as a real
// server does.
func Signed(keysURL, audience string, next http.Handler) http.Handler {
	return &trusting{keysURL: keysURL, audience: audience, next: next}
}

func (server *trusting) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	token, _ := strings.CutPrefix(request.Header.Get("Authorization"), "Bearer ")

	if why := server.check(request.Context(), token); why != "" {
		writer.Header().Set("WWW-Authenticate", `Bearer error="invalid_token", error_description="`+why+`"`)
		http.Error(writer, why, http.StatusUnauthorized)

		return
	}

	server.next.ServeHTTP(writer, request)
}

// check returns what is wrong with a token, or nothing.
func (server *trusting) check(ctx context.Context, token string) string {
	parsed, parseErr := jose.ParseSignedCompact(token, []jose.SignatureAlgorithm{jose.ES256})
	if parseErr != nil || len(parsed.Signatures) != 1 {
		return "no token the gateway signed"
	}

	key, known := server.key(ctx, parsed.Signatures[0].Header.KeyID)
	if !known {
		return "signed with a key the gateway doesn't publish"
	}

	payload, verifyErr := parsed.Verify(key)
	if verifyErr != nil {
		return "the signature is wrong"
	}

	var said struct {
		Subject  string `json:"sub"`
		Audience string `json:"aud"`
		Expires  int64  `json:"exp"`
	}

	switch decodeErr := json.Unmarshal(payload, &said); {
	case decodeErr != nil || said.Subject == "":
		return "the token names nobody"
	case said.Audience != server.audience:
		return "the token is for " + strconv.Quote(said.Audience)
	case time.Now().Unix() >= said.Expires: //nolint:golint-sl,nolintlint // A fake server checks against the real time, as the tokens it gets are made.
		return "the token has ended"
	}

	return ""
}

// key finds a key of the gateway, and asks for the keys again if it is
// not among those it has.
func (server *trusting) key(ctx context.Context, id string) (jose.JSONWebKey, bool) {
	server.mutex.Lock()
	defer server.mutex.Unlock()

	if found := server.keys.Key(id); len(found) == 1 {
		return found[0], true
	}

	if time.Since(server.asked) < keysEvery { //nolint:golint-sl,nolintlint // A fake server paces itself by the real time.
		return jose.JSONWebKey{}, false
	}

	server.asked = time.Now() //nolint:golint-sl,nolintlint // As above.

	bounded, cancel := context.WithTimeout(ctx, keysTimeout)
	defer cancel()

	request, buildErr := http.NewRequestWithContext(bounded, http.MethodGet, server.keysURL, nil) //nolint:gosec // G704: the address is the one this fake was started with.
	if buildErr != nil {
		return jose.JSONWebKey{}, false
	}

	answer, sendErr := (&http.Client{Timeout: keysTimeout}).Do(request) //nolint:gosec // G704: as above.
	if sendErr != nil {
		return jose.JSONWebKey{}, false
	}

	defer func() { _ = answer.Body.Close() }()

	var keys jose.JSONWebKeySet
	if decodeErr := json.NewDecoder(answer.Body).Decode(&keys); decodeErr != nil {
		return jose.JSONWebKey{}, false
	}

	server.keys = keys

	found := keys.Key(id)

	return append(found, jose.JSONWebKey{})[0], len(found) == 1
}

// Exchange is an authorization server that gives a token for a server in
// exchange for a person's own, in both flows the gateway speaks, and what
// guards a server that wants such a token.
type Exchange struct {
	subject func(token string) (string, bool)

	mutex sync.Mutex
	asked []url.Values
}

// NewExchange returns one. Subject says whom a person's token names, and
// whether it is valid at all.
func NewExchange(subject func(token string) (string, bool)) *Exchange {
	return &Exchange{subject: subject}
}

// Asked returns the requests it got so far.
func (exchange *Exchange) Asked() []url.Values {
	exchange.mutex.Lock()
	defer exchange.mutex.Unlock()

	return append([]url.Values(nil), exchange.asked...)
}

// ServeHTTP is the token endpoint.
func (exchange *Exchange) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	_ = request.ParseForm()
	form := request.PostForm

	exchange.mutex.Lock()
	exchange.asked = append(exchange.asked, form)
	number := len(exchange.asked)
	exchange.mutex.Unlock()

	given, target := form.Get("subject_token"), form.Get("audience")
	if form.Get("grant_type") == "urn:ietf:params:oauth:grant-type:jwt-bearer" {
		given, target = form.Get("assertion"), form.Get("scope")
	}

	subject, valid := exchange.subject(given)

	writer.Header().Set("Content-Type", "application/json")

	switch {
	case form.Get("client_id") == "" || form.Get("client_assertion") == "" && form.Get("client_secret") == "":
		writer.WriteHeader(http.StatusUnauthorized)
		_, _ = writer.Write([]byte(`{"error":"invalid_client","error_description":"The client didn't prove who it is."}`))
	case !valid:
		writer.WriteHeader(http.StatusBadRequest)
		_, _ = writer.Write([]byte(`{"error":"invalid_grant","error_description":"The token to exchange is not valid here."}`))
	case target == "":
		writer.WriteHeader(http.StatusBadRequest)
		_, _ = writer.Write([]byte(`{"error":"invalid_target","error_description":"Nothing says what the token is for."}`))
	default:
		// A struct of strings and a number always encodes.
		body, _ := json.Marshal(map[string]any{ //nolint:gosec // G101: a fake's made-up token and the name of its kind.
			"access_token": exchangedPrefix + url.QueryEscape(target) + "." + url.QueryEscape(subject) + "." + strconv.Itoa(number),
			"token_type":   "Bearer", "expires_in": 3600, "issued_token_type": "urn:ietf:params:oauth:token-type:access_token",
		})

		_, _ = writer.Write(body)
	}
}

// Protect lets through what carries a token this server gave for the
// target.
func (exchange *Exchange) Protect(target string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		token, _ := strings.CutPrefix(request.Header.Get("Authorization"), "Bearer ")

		if !strings.HasPrefix(token, exchangedPrefix+url.QueryEscape(target)+".") {
			writer.Header().Set("WWW-Authenticate", `Bearer error="invalid_token"`)
			http.Error(writer, "no token for "+target, http.StatusUnauthorized)

			return
		}

		next.ServeHTTP(writer, request)
	})
}
