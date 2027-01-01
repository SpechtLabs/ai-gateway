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
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/identity"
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

	return newSetupAt(t, publicURL, options...)
}

func newSetupAt(t *testing.T, address string, options ...session.Option) *setup {
	t.Helper()

	test := &setup{now: time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)}
	clock := func() time.Time { return test.now }
	test.issuer = newIssuer(t, clock)
	test.state = &values{now: clock, stored: map[string][]byte{}, ends: map[string]time.Time{}}

	verifier := jwt.New([]config.Issuer{{
		Name: "entra", Issuer: test.issuer.URL, Audiences: []string{"web", "cli"}, UserClaim: "oid", NameClaim: "name", GroupsClaim: "roles",
	}}, jwt.WithClock(clock))
	settings := session.Settings{Name: "entra", Issuer: test.issuer.URL, ClientID: "web", Scopes: []string{"openid"}, PublicURL: address}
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

// A proxy serves the gateway below a path and takes the path away. Whatever
// else shares the address must not get the session.
func TestSignInBelowAPath(t *testing.T) {
	t.Parallel()

	for wanted, want := range map[string]string{
		"":                         "/aigw/",
		"/aigw/ui/sessions?q=a":    "/aigw/ui/sessions?q=a",
		"/":                        "/aigw/",
		"/ui/":                     "/aigw/",
		"/aigwx/ui/":               "/aigw/",
		"/aigw/../ui/":             "/aigw/",
		"/aigw/%2e%2e/ui/":         "/aigw/",
		"https://evil.example.com": "/aigw/",
	} {
		test, cookies := newSetupAt(t, publicURL+"/aigw/"), browser{}

		first := cookies.send(test.manager, http.MethodGet, "/auth/login?return="+url.QueryEscape(wanted), nil)

		asked, parseErr := url.Parse(first.Header.Get("Location"))
		if parseErr != nil || asked.Query().Get("redirect_uri") != publicURL+"/aigw/auth/callback" {
			t.Fatalf("the issuer is asked to send people to %q, %v", asked.Query().Get("redirect_uri"), parseErr)
		}

		back := strings.Replace(test.issuer.approve(t, first.Header.Get("Location")), "/aigw/auth/", "/auth/", 1)

		response := cookies.send(test.manager, http.MethodGet, back, nil)
		if response.StatusCode != http.StatusSeeOther || response.Header.Get("Location") != want {
			t.Errorf("return to %q = %d to %q, want %q", wanted, response.StatusCode, response.Header.Get("Location"), want)
		}

		cookie := cookies["__Secure-aigw-session"]
		if cookie == nil || cookie.Path != "/aigw/" || !cookie.HttpOnly || !cookie.Secure || cookie.Domain != "" {
			t.Fatalf("cookie = %+v", cookie)
		}

		if caller, callerErr := cookies.authenticate(t, test.manager); callerErr != nil || caller.ID != "entra:11" {
			t.Errorf("caller = %+v, %v", caller, callerErr)
		}
	}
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

// The admin role makes whoever signs in a user. It is told once per sign-in,
// with what the token said, and never about a sign-in that failed.
func TestSignInIsTold(t *testing.T) {
	t.Parallel()

	type told struct {
		principal identity.Principal
		at        time.Time
	}

	var heard []told

	test := newSetup(t, session.WithSignedIn(func(_ context.Context, principal identity.Principal, at time.Time) {
		heard = append(heard, told{principal: principal, at: at})
	}))

	if refused := (browser{}).send(test.manager, http.MethodGet, "/auth/callback?state=unknown&code=x", nil); refused.StatusCode != http.StatusBadRequest {
		t.Fatalf("a callback nobody started = %d", refused.StatusCode)
	}

	if len(heard) != 0 {
		t.Fatalf("told about a sign-in that failed: %+v", heard)
	}

	if response := test.signIn(t, browser{}, "/auth/login"); response.StatusCode != http.StatusSeeOther {
		t.Fatalf("sign-in = %d", response.StatusCode)
	}

	if len(heard) != 1 {
		t.Fatalf("told %d times, want once", len(heard))
	}

	if got := heard[0]; got.principal.ID != "entra:11" || got.principal.Name != "Eva Example" || len(got.principal.Groups) != 1 || !got.at.Equal(test.now) {
		t.Errorf("told = %+v", got)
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

	// Every sign-in that starts is stored, and nobody has to be anybody for
	// it, so what is stored has to be small.
	longest := "/" + strings.Repeat("a", 2047)

	for wanted, want := range map[string]string{
		longest: longest, longest + "a": "/",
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

// A session outlives the token it began with, so the directory is asked at
// every use: who was disabled since is out at once, and groups that changed
// since apply without a new sign-in.
func TestDirectory(t *testing.T) {
	t.Parallel()

	var (
		refusal humane.Error
		extra   []string
	)

	test := newSetup(t, session.WithDirectory(func(principal identity.Principal) (identity.Principal, humane.Error) {
		if refusal != nil {
			return identity.Principal{}, refusal
		}

		principal.Groups = append(slices.Clone(principal.Groups), extra...)

		return principal, nil
	}))
	cookies := browser{}

	if response := test.signIn(t, cookies, "/auth/login"); response.StatusCode != http.StatusSeeOther {
		t.Fatalf("sign-in = %d", response.StatusCode)
	}

	token := test.issuer.sign(t, map[string]any{"iss": test.issuer.URL, "aud": "cli", "oid": "11", "iat": test.now.Unix(), "exp": test.now.Add(time.Hour).Unix()})
	bearer := httptest.NewRequest(http.MethodGet, publicURL, nil)
	bearer.Header.Set("Authorization", "Bearer "+token)

	steps := []struct {
		name      string
		refusal   humane.Error
		extra     []string
		wantGroup string
	}{
		{name: "as signed in"},
		{name: "a group arrives", extra: []string{"engineers"}, wantGroup: "engineers"},
		{name: "disabled", refusal: humane.Wrap(identity.ErrDeactivated, "Your account is disabled.", "Ask an administrator.")},
		{name: "enabled again", extra: []string{"builders"}, wantGroup: "builders"},
	}

	for _, step := range steps {
		refusal, extra = step.refusal, step.extra

		byCookie, cookieErr := cookies.authenticate(t, test.manager)
		byToken, tokenErr := test.manager.Authenticate(bearer)

		for kind, got := range map[string]humane.Error{"cookie": cookieErr, "token": tokenErr} {
			if (got != nil) != (step.refusal != nil) || (got != nil && !errors.Is(got, identity.ErrDeactivated)) {
				t.Errorf("%s, %s: error = %v", step.name, kind, got)
			}
		}

		if step.refusal != nil {
			continue
		}

		if byCookie.ID != "entra:11" || !byCookie.Cookie || byToken.ID != "entra:11" || byToken.Cookie {
			t.Errorf("%s: callers = %+v, %+v", step.name, byCookie, byToken)
		}

		if step.wantGroup != "" && (!slices.Contains(byCookie.Groups, step.wantGroup) || !slices.Contains(byToken.Groups, step.wantGroup)) {
			t.Errorf("%s: groups = %v, %v", step.name, byCookie.Groups, byToken.Groups)
		}
	}

	// A group of the directory is not written into the session: it has to
	// go when the directory drops it.
	extra = nil

	if caller, callerErr := cookies.authenticate(t, test.manager); callerErr != nil || slices.Contains(caller.Groups, "builders") {
		t.Errorf("after the group went: %+v, %v", caller, callerErr)
	}

	// Who is disabled gets no session in the first place.
	refusal = humane.Wrap(identity.ErrDeactivated, "Your account is disabled.", "Ask an administrator.")
	fresh := browser{}

	test.signIn(t, fresh, "/auth/login")

	refusal = nil

	if _, callerErr := fresh.authenticate(t, test.manager); callerErr == nil {
		t.Error("a sign-in of a disabled person left a session")
	}
}
