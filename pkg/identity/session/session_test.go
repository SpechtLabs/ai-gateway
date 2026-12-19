package session_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/identity/jwt"
	"github.com/spechtlabs/ai-gateway/pkg/identity/session"
)

const publicURL = "https://gateway.example.com"

// issuer is a small OIDC issuer that checks what a real one would.
type issuer struct {
	*httptest.Server
	key *rsa.PrivateKey

	mutex sync.Mutex
	codes map[string]url.Values // The sign-in each code belongs to.
	forms []url.Values

	// changeClaims breaks the tokens on purpose.
	changeClaims func(claims map[string]any)
	now          func() time.Time
}

func newIssuer(t *testing.T, now func() time.Time) *issuer {
	t.Helper()

	key, keyErr := rsa.GenerateKey(rand.Reader, 2048)
	if keyErr != nil {
		t.Fatal(keyErr)
	}

	fake := &issuer{key: key, codes: map[string]url.Values{}, now: now, changeClaims: func(map[string]any) {}}
	mux := http.NewServeMux()
	answer := func(writer http.ResponseWriter, value any) {
		writer.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(writer).Encode(value)
	}

	mux.HandleFunc("GET /.well-known/openid-configuration", func(writer http.ResponseWriter, _ *http.Request) {
		answer(writer, map[string]any{
			"issuer": fake.URL, "authorization_endpoint": fake.URL + "/authorize", "token_endpoint": fake.URL + "/token",
			"jwks_uri": fake.URL + "/keys", "id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})
	mux.HandleFunc("GET /keys", func(writer http.ResponseWriter, _ *http.Request) {
		answer(writer, jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: key.Public(), KeyID: "k", Algorithm: "RS256", Use: "sig"}}})
	})
	mux.HandleFunc("POST /token", func(writer http.ResponseWriter, request *http.Request) {
		_ = request.ParseForm()

		fake.mutex.Lock()
		defer fake.mutex.Unlock()

		fake.forms = append(fake.forms, request.PostForm)
		asked, known := fake.codes[request.PostForm.Get("code")]
		delete(fake.codes, request.PostForm.Get("code"))

		sum := sha256.Sum256([]byte(request.PostForm.Get("code_verifier")))
		if !known || asked.Get("code_challenge") != base64.RawURLEncoding.EncodeToString(sum[:]) || asked.Get("code_challenge_method") != "S256" {
			http.Error(writer, `{"error":"invalid_grant"}`, http.StatusBadRequest)

			return
		}

		claims := map[string]any{
			"iss": fake.URL, "aud": "web", "oid": "11", "name": "Eva Example", "roles": []string{"admin"},
			"iat": now().Unix(), "exp": now().Add(time.Hour).Unix(), "nonce": asked.Get("nonce"),
		}
		fake.changeClaims(claims)
		answer(writer, map[string]any{"access_token": "x", "token_type": "Bearer", "id_token": fake.sign(t, claims)})
	})

	fake.Server = httptest.NewServer(mux)
	t.Cleanup(fake.Close)

	return fake
}

func (fake *issuer) sign(t *testing.T, claims map[string]any) string {
	t.Helper()

	signer, signerErr := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: jose.JSONWebKey{Key: fake.key, KeyID: "k"}}, nil)
	if signerErr != nil {
		t.Fatal(signerErr)
	}

	payload, _ := json.Marshal(claims)

	signed, signErr := signer.Sign(payload)
	if signErr != nil {
		t.Fatal(signErr)
	}

	token, _ := signed.CompactSerialize()

	return token
}

// approve is a person who agrees at the issuer. It returns the way back.
func (fake *issuer) approve(t *testing.T, location string) string {
	t.Helper()

	address, parseErr := url.Parse(location)
	if parseErr != nil || !strings.HasPrefix(location, fake.URL+"/authorize?") {
		t.Fatalf("the browser was sent to %q", location)
	}

	asked, code := address.Query(), rand.Text()

	fake.mutex.Lock()
	defer fake.mutex.Unlock()

	fake.codes[code] = asked

	return asked.Get("redirect_uri") + "?" + url.Values{"code": {code}, "state": {asked.Get("state")}}.Encode()
}

// values is the shared state, in memory.
type values struct {
	mutex  sync.Mutex
	now    func() time.Time
	stored map[string][]byte
	ends   map[string]time.Time
	fail   bool
}

func (state *values) Put(_ context.Context, key string, value []byte, keep time.Duration) humane.Error {
	state.mutex.Lock()
	defer state.mutex.Unlock()

	if state.fail {
		return humane.New("Redis is away.", "Wait.")
	}

	state.stored[key], state.ends[key] = value, state.now().Add(keep)

	return nil
}

func (state *values) Take(_ context.Context, key string, remove bool) ([]byte, humane.Error) {
	state.mutex.Lock()
	defer state.mutex.Unlock()

	if state.fail {
		return nil, humane.New("Redis is away.", "Wait.")
	}

	if !state.now().Before(state.ends[key]) {
		return nil, nil
	}

	value := state.stored[key]
	if remove {
		delete(state.stored, key)
	}

	return value, nil
}

// browser keeps cookies.
type browser map[string]*http.Cookie

func (cookies browser) send(manager *session.Manager, method, target string, change func(*http.Request)) *http.Response {
	mux := http.NewServeMux()
	manager.Register(mux)

	request := httptest.NewRequest(method, target, nil)
	for _, cookie := range cookies {
		request.AddCookie(cookie)
	}

	if change != nil {
		change(request)
	}

	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, request)

	response := recorder.Result()
	for _, cookie := range response.Cookies() {
		cookies[cookie.Name] = cookie
		if cookie.MaxAge < 0 {
			delete(cookies, cookie.Name)
		}
	}

	return response
}

func (cookies browser) authenticate(t *testing.T, manager *session.Manager) (session.Caller, humane.Error) {
	t.Helper()

	request := httptest.NewRequest(http.MethodGet, publicURL, nil)
	for _, cookie := range cookies {
		request.AddCookie(cookie)
	}

	return manager.Authenticate(request)
}

type setup struct {
	issuer  *issuer
	state   *values
	manager *session.Manager
	now     time.Time
}

func newSetup(t *testing.T, options ...session.Option) *setup {
	t.Helper()

	test := &setup{now: time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)}
	clock := func() time.Time { return test.now }
	test.issuer = newIssuer(t, clock)
	test.state = &values{now: clock, stored: map[string][]byte{}, ends: map[string]time.Time{}}

	verifier := jwt.New([]config.Issuer{{
		Name: "entra", Issuer: test.issuer.URL, Audiences: []string{"web", "cli"}, UserClaim: "oid", NameClaim: "name", GroupsClaim: "roles",
	}}, jwt.WithClock(clock))
	settings := session.Settings{Name: "entra", Issuer: test.issuer.URL, ClientID: "web", Scopes: []string{"openid"}, PublicURL: publicURL}
	test.manager = session.New(settings, verifier, test.state, append(options, session.WithClock(clock))...)

	return test
}

// signIn goes all the way and returns the last answer.
func (test *setup) signIn(t *testing.T, cookies browser, path string) *http.Response {
	t.Helper()

	first := cookies.send(test.manager, http.MethodGet, path, nil)
	if first.StatusCode != http.StatusSeeOther {
		t.Fatalf("status = %d", first.StatusCode)
	}

	return cookies.send(test.manager, http.MethodGet, test.issuer.approve(t, first.Header.Get("Location")), nil)
}

func TestSignIn(t *testing.T) {
	t.Parallel()

	test, cookies := newSetup(t), browser{}

	response := test.signIn(t, cookies, "/auth/login?return=%2Fsessions%3Fq%3Da")
	if response.StatusCode != http.StatusSeeOther || response.Header.Get("Location") != "/sessions?q=a" {
		t.Fatalf("answer = %d to %q", response.StatusCode, response.Header.Get("Location"))
	}

	cookie := cookies["__Host-aigw-session"]
	if cookie == nil || !cookie.HttpOnly || !cookie.Secure || cookie.SameSite != http.SameSiteLaxMode || cookie.Path != "/" || cookie.Domain != "" {
		t.Fatalf("cookie = %+v", cookie)
	}

	caller, callerErr := cookies.authenticate(t, test.manager)
	if callerErr != nil || caller.ID != "entra:11" || caller.Name != "Eva Example" || !caller.Cookie || len(caller.Groups) != 1 {
		t.Errorf("caller = %+v, %v", caller, callerErr)
	}

	for key := range test.state.stored {
		if strings.Contains(key, cookie.Value) {
			t.Error("the state holds the cookie's value")
		}
	}

	// Signing out needs the header, and then the old cookie is worthless.
	stolen := browser{cookie.Name: cookie}

	if refused := cookies.send(test.manager, http.MethodPost, "/auth/logout", nil); refused.StatusCode != http.StatusForbidden {
		t.Errorf("sign-out without the header = %d", refused.StatusCode)
	}

	if done := cookies.send(test.manager, http.MethodPost, "/auth/logout", func(request *http.Request) { request.Header.Set("X-Aigw-Csrf", "1") }); done.StatusCode != http.StatusNoContent {
		t.Errorf("sign-out = %d", done.StatusCode)
	}

	if _, stolenErr := stolen.authenticate(t, test.manager); stolenErr == nil || cookies["__Host-aigw-session"] != nil {
		t.Error("the session survived the sign-out")
	}
}

func TestSessionFixation(t *testing.T) {
	t.Parallel()

	test := newSetup(t)
	planted := &http.Cookie{Name: "__Host-aigw-session", Value: "planted"}
	cookies := browser{planted.Name: planted}

	test.signIn(t, cookies, "/auth/login")

	if cookies[planted.Name].Value == "planted" {
		t.Error("the sign-in kept the planted ID")
	}

	if _, plantedErr := (browser{planted.Name: planted}).authenticate(t, test.manager); plantedErr == nil {
		t.Error("the planted ID is signed in")
	}

	// A second sign-in replaces the first.
	before := cookies[planted.Name]
	test.signIn(t, cookies, "/auth/login")

	if _, beforeErr := (browser{before.Name: before}).authenticate(t, test.manager); beforeErr == nil {
		t.Error("the old session is still valid")
	}
}

func TestCallbackRefuses(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		claims func(claims map[string]any)
		change func(test *setup, cookies browser, back string) string
		want   int
	}{
		{name: "another browser", want: 400, change: func(_ *setup, cookies browser, back string) string { clear(cookies); return back }},
		{name: "an unknown state", want: 400, change: func(_ *setup, _ browser, back string) string { return back + "x" }},
		{name: "a used state", want: 400, change: func(test *setup, cookies browser, back string) string {
			cookies.send(test.manager, http.MethodGet, back, nil)

			return back
		}},
		{name: "a late answer", want: 400, change: func(test *setup, _ browser, back string) string {
			test.now = test.now.Add(11 * time.Minute)

			return back
		}},
		{name: "no approval", want: 400, change: func(_ *setup, _ browser, back string) string {
			address, _ := url.Parse(back)

			return publicURL + "/auth/callback?error=access_denied&state=" + address.Query().Get("state")
		}},
		{name: "an invented code", want: 403, change: func(_ *setup, _ browser, back string) string { return strings.Replace(back, "code=", "code=x", 1) }},
		{name: "the nonce of another sign-in", want: 403, claims: func(claims map[string]any) { claims["nonce"] = "other" }},
		{name: "no nonce", want: 403, claims: func(claims map[string]any) { delete(claims, "nonce") }},
		{name: "the audience of another app", want: 403, claims: func(claims map[string]any) { claims["aud"] = []string{"cli"} }},
		{name: "an expired token", want: 403, claims: func(claims map[string]any) { claims["exp"] = claims["iat"].(int64) - 7200 }},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			test, cookies := newSetup(t), browser{}
			if tc.claims != nil {
				test.issuer.changeClaims = tc.claims
			}

			first := cookies.send(test.manager, http.MethodGet, "/auth/login", nil)
			back := test.issuer.approve(t, first.Header.Get("Location"))

			if tc.change != nil {
				back = tc.change(test, cookies, back)
				delete(cookies, "__Host-aigw-session")
			}

			response := cookies.send(test.manager, http.MethodGet, back, nil)
			if response.StatusCode != tc.want || cookies["__Host-aigw-session"] != nil {
				body, _ := io.ReadAll(response.Body)
				t.Errorf("status = %d, want %d: %s", response.StatusCode, tc.want, body)
			}
		})
	}
}

func TestReturnPath(t *testing.T) {
	t.Parallel()

	test := newSetup(t)

	for wanted, want := range map[string]string{
		"/sessions/view?id=a%2Fb": "/sessions/view?id=a%2Fb", "": "/", "https://evil.example": "/", "//evil.example": "/",
		`/\evil.example`: "/", "/\t/evil.example": "/", "evil.example": "/", "javascript:alert(1)": "/", "/\n/evil.example": "/",
	} {
		if got := test.signIn(t, browser{}, "/auth/login?return="+url.QueryEscape(wanted)).Header.Get("Location"); got != want {
			t.Errorf("return %q goes to %q, want %q", wanted, got, want)
		}
	}
}

func TestExpiry(t *testing.T) {
	t.Parallel()

	test, cookies := newSetup(t), browser{}
	test.signIn(t, cookies, "/auth/login")

	// Regular use keeps it alive, but not forever.
	hours := 0
	for ; hours < 100; hours++ {
		if _, callerErr := cookies.authenticate(t, test.manager); callerErr != nil {
			break
		}

		test.now = test.now.Add(30 * time.Minute)
	}

	if hours != 24 {
		t.Errorf("the session lasted %d half hours, want 24", hours)
	}

	test.signIn(t, cookies, "/auth/login")
	test.now = test.now.Add(time.Hour)

	if _, callerErr := cookies.authenticate(t, test.manager); callerErr == nil {
		t.Error("an unused session is still valid after an hour")
	}
}

func TestStateAway(t *testing.T) {
	t.Parallel()

	test, cookies := newSetup(t), browser{}
	test.signIn(t, cookies, "/auth/login")
	test.state.fail = true

	_, callerErr := cookies.authenticate(t, test.manager)
	if _, isState := errors.AsType[*session.StateError](callerErr); !isState {
		t.Errorf("error = %v", callerErr)
	}
}

func TestBearer(t *testing.T) {
	t.Parallel()

	test := newSetup(t)
	token := test.issuer.sign(t, map[string]any{"iss": test.issuer.URL, "aud": "cli", "oid": "7", "iat": test.now.Unix(), "exp": test.now.Add(time.Hour).Unix()})

	for header, want := range map[string]string{"Bearer " + token: "entra:7", "Bearer " + token + "x": "", "Basic eDp5": "", "": ""} {
		request := httptest.NewRequest(http.MethodGet, publicURL, nil)
		if header != "" {
			request.Header.Set("Authorization", header)
		}

		caller, callerErr := test.manager.Authenticate(request)
		if caller.ID != want || (callerErr == nil) != (want != "") || caller.Cookie {
			t.Errorf("caller = %+v, %v, want %q", caller, callerErr, want)
		}
	}
}

func TestCredential(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		credential session.Credential
		want       map[string]string
	}{
		"assertion": {credential: session.Credential{Assertion: "signed"}, want: map[string]string{"client_assertion": "signed", "client_id": "web", "client_secret": ""}},
		"public":    {want: map[string]string{"client_assertion": "", "client_id": "web", "client_secret": ""}},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			test := newSetup(t, session.WithCredential(func(context.Context) (session.Credential, humane.Error) { return tc.credential, nil }))
			test.signIn(t, browser{}, "/auth/login")

			if len(test.issuer.forms) != 1 {
				t.Fatalf("%d requests for a token", len(test.issuer.forms))
			}

			for field, want := range tc.want {
				if got := test.issuer.forms[0].Get(field); got != want {
					t.Errorf("%s = %q, want %q", field, got, want)
				}
			}
		})
	}
}
