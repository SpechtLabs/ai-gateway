package exchange_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/mcp/exchange"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/upstream"
)

const eva = "corp:eva"

type secret string

func (value secret) Token(context.Context) (string, humane.Error) { return string(value), nil }

// authority is a token endpoint that notes what it was asked and answers
// what a test tells it to.
type authority struct {
	mutex  sync.Mutex
	forms  []url.Values
	status int
	body   string
}

func (fake *authority) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	_ = request.ParseForm()

	fake.mutex.Lock()
	fake.forms = append(fake.forms, request.PostForm)
	status, body, number := fake.status, fake.body, len(fake.forms)
	fake.mutex.Unlock()

	if body == "" {
		body = `{"access_token":"exchanged-` + strconv.Itoa(number) + `","token_type":"Bearer","expires_in":3600}`
	}

	if status == 0 {
		status = http.StatusOK
	}

	writer.Header().Set("Content-Type", "application/json")
	writer.WriteHeader(status)
	_, _ = writer.Write([]byte(body))
}

func (fake *authority) asked() []url.Values {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()

	return append([]url.Values(nil), fake.forms...)
}

func (fake *authority) answer(status int, body string) {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()

	fake.status, fake.body = status, body
}

func newAuthority(t *testing.T) (*authority, string) {
	t.Helper()

	fake := &authority{}
	server := httptest.NewServer(fake)

	t.Cleanup(server.Close)

	return fake, server.URL + "/token"
}

func with(t *testing.T, token string) context.Context {
	t.Helper()

	return upstream.WithPerson(t.Context(), upstream.Person{Name: "eva@example.com", Token: token})
}

func TestTheRequestOfEachFlow(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		server exchange.Server
		want   map[string]string
		absent []string
	}{
		{
			name:   "a token exchange",
			server: exchange.Server{ClientID: "gateway", Secret: secret("s3"), Audience: "wiki", Resource: "https://wiki.example.com/mcp", Scope: "read"},
			want: map[string]string{
				"grant_type": "urn:ietf:params:oauth:grant-type:token-exchange", "subject_token": "person-token",
				"subject_token_type":   "urn:ietf:params:oauth:token-type:access_token",
				"requested_token_type": "urn:ietf:params:oauth:token-type:access_token",
				"client_id":            "gateway", "client_secret": "s3", "audience": "wiki", "resource": "https://wiki.example.com/mcp", "scope": "read",
			},
			absent: []string{"assertion", "client_assertion", "requested_token_use"},
		},
		{
			name:   "on behalf of, with a federated client",
			server: exchange.Server{OnBehalfOf: true, ClientID: "gateway", Assertion: secret("identity-token"), Scope: "api://wiki/.default"},
			want: map[string]string{
				"grant_type": "urn:ietf:params:oauth:grant-type:jwt-bearer", "assertion": "person-token", "requested_token_use": "on_behalf_of",
				"client_id": "gateway", "client_assertion": "identity-token", "scope": "api://wiki/.default",
				"client_assertion_type": "urn:ietf:params:oauth:client-assertion-type:jwt-bearer",
			},
			absent: []string{"subject_token", "client_secret", "audience", "resource"},
		},
		{
			name:   "a public client",
			server: exchange.Server{Audience: "wiki"},
			want:   map[string]string{"subject_token": "person-token", "audience": "wiki"},
			absent: []string{"client_id", "client_secret", "client_assertion", "client_assertion_type", "scope"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			fake, address := newAuthority(t)
			tc.server.TokenURL = address

			token, tokenErr := exchange.New(map[string]exchange.Server{"wiki": tc.server}).Token(with(t, "person-token"), eva, "wiki")
			if tokenErr != nil || token != "exchanged-1" {
				t.Fatalf("Token() = %q, %v", token, tokenErr)
			}

			form := fake.asked()[0]

			for name, want := range tc.want {
				if form.Get(name) != want {
					t.Errorf("%s is %q, want %q", name, form.Get(name), want)
				}
			}

			for _, name := range tc.absent {
				if form.Has(name) {
					t.Errorf("the request has %s", name)
				}
			}
		})
	}
}

// A token is asked for once and used until shortly before it ends, per
// person and server, and again when the person comes with another token.
func TestATokenIsKept(t *testing.T) {
	t.Parallel()

	fake, address := newAuthority(t)
	now := time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)

	var clock sync.Mutex

	exchanger := exchange.New(map[string]exchange.Server{"wiki": {TokenURL: address, Audience: "wiki"}, "hr": {TokenURL: address, Audience: "hr"}},
		exchange.WithClock(func() time.Time {
			clock.Lock()
			defer clock.Unlock()

			return now
		}))

	move := func(by time.Duration) {
		clock.Lock()
		defer clock.Unlock()

		now = now.Add(by)
	}

	steps := []struct {
		name   string
		move   time.Duration
		user   string
		token  string
		server string
		want   string
	}{
		{name: "the first call asks", user: eva, token: "t1", server: "wiki", want: "exchanged-1"},
		{name: "the next one doesn't", user: eva, token: "t1", server: "wiki", want: "exchanged-1"},
		{name: "another server asks", user: eva, token: "t1", server: "hr", want: "exchanged-2"},
		{name: "another person asks", user: "corp:ben", token: "t9", server: "wiki", want: "exchanged-3"},
		{name: "58 minutes later it still holds", move: 58 * time.Minute, user: eva, token: "t1", server: "wiki", want: "exchanged-1"},
		{name: "a minute before its end it doesn't", move: 90 * time.Second, user: eva, token: "t1", server: "wiki", want: "exchanged-4"},
		{name: "a person who signed in again asks", user: eva, token: "t2", server: "wiki", want: "exchanged-5"},
	}

	for _, step := range steps {
		move(step.move)

		token, tokenErr := exchanger.Token(with(t, step.token), step.user, step.server)
		if tokenErr != nil || token != step.want {
			t.Fatalf("%s: Token() = %q, %v, want %q", step.name, token, tokenErr, step.want)
		}
	}

	// A token the server refused is not handed out again.
	renewed, renewErr := exchanger.Renew(with(t, "t2"), eva, "wiki", "exchanged-5")
	if renewErr != nil || renewed != "exchanged-6" {
		t.Errorf("Renew() = %q, %v", renewed, renewErr)
	}

	// An authorization server that gives the same token again has no other.
	fake.answer(http.StatusOK, `{"access_token":"same","expires_in":60}`)

	first, _ := exchanger.Renew(with(t, "t2"), eva, "wiki", "exchanged-6")
	if _, sameErr := exchanger.Renew(with(t, "t2"), eva, "wiki", first); sameErr == nil || !strings.Contains(sameErr.Error(), "doesn't accept the token") {
		t.Errorf("Renew() with the same token again = %v", sameErr)
	}
}

// Many calls of one person at once ask once.
func TestManyCallsAskOnce(t *testing.T) {
	t.Parallel()

	fake, address := newAuthority(t)
	exchanger := exchange.New(map[string]exchange.Server{"wiki": {TokenURL: address, Audience: "wiki"}})

	var group sync.WaitGroup

	for range 32 {
		group.Go(func() {
			if token, tokenErr := exchanger.Token(with(t, "t1"), eva, "wiki"); tokenErr != nil || token != "exchanged-1" {
				t.Errorf("Token() = %q, %v", token, tokenErr)
			}
		})
	}

	group.Wait()

	if asked := len(fake.asked()); asked != 1 {
		t.Errorf("the authorization server was asked %d times, want once", asked)
	}
}

func TestWhatGoesWrong(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		token  string
		server string
		status int
		body   string
		want   string
		advice string
	}{
		{name: "no token of the identity provider", server: "wiki", want: "this request came without one", advice: "aigw setup"},
		{name: "a server without exchange", token: "t1", server: "github", want: "exchanges no tokens"},
		{name: "consent is missing", token: "t1", server: "wiki", status: http.StatusBadRequest,
			body: `{"error":"invalid_grant","error_description":"AADSTS65001: The user or administrator has not consented.\r\nTrace ID: 1"}`,
			want: "It says: AADSTS65001: The user or administrator has not consented. Trace ID: 1", advice: "aigw login"},
		{name: "the client is refused", token: "t1", server: "wiki", status: http.StatusUnauthorized, body: `{"error":"invalid_client"}`, want: "doesn't accept the gateway as a client", advice: "exchange"},
		{name: "the target is refused", token: "t1", server: "wiki", status: http.StatusBadRequest, body: `{"error":"invalid_target"}`, want: "refuses what the gateway asks for"},
		{name: "an error page", token: "t1", server: "wiki", status: http.StatusBadGateway, body: `<html>`, want: "answered Bad Gateway", advice: "Try again"},
		{name: "a success without a token", token: "t1", server: "wiki", body: `{}`, want: "gave no token"},
		{name: "a token the gateway can't send", token: "t1", server: "wiki", body: `{"access_token":"x","token_type":"DPoP"}`, want: "of the kind DPoP"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			fake, address := newAuthority(t)
			fake.answer(tc.status, tc.body)

			token, tokenErr := exchange.New(map[string]exchange.Server{"wiki": {TokenURL: address, Audience: "wiki"}}).Token(with(t, tc.token), eva, tc.server)
			if tokenErr == nil || token != "" || !strings.Contains(tokenErr.Error(), tc.want) {
				t.Fatalf("Token() = %q, %v, want %q", token, tokenErr, tc.want)
			}

			if !strings.Contains(strings.Join(tokenErr.Advice(), " "), tc.advice) {
				t.Errorf("the advice is %q, want %q in it", tokenErr.Advice(), tc.advice)
			}

			if strings.Contains(tokenErr.Display(), "t1") && tc.token != "" {
				t.Errorf("the error names the person's token: %s", tokenErr.Display())
			}
		})
	}
}

// A token endpoint that redirects is not followed: the person's token
// would go somewhere nobody configured.
func TestARedirectIsNotFollowed(t *testing.T) {
	t.Parallel()

	other, elsewhere := newAuthority(t)

	redirecting := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		http.Redirect(writer, request, elsewhere, http.StatusTemporaryRedirect)
	}))

	t.Cleanup(redirecting.Close)

	_, tokenErr := exchange.New(map[string]exchange.Server{"wiki": {TokenURL: redirecting.URL, Audience: "wiki"}}).Token(with(t, "t1"), eva, "wiki")
	if tokenErr == nil || len(other.asked()) != 0 {
		t.Errorf("Token() = %v, and the other address was asked %d times", tokenErr, len(other.asked()))
	}
}
