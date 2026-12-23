package connect_test

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spechtlabs/go-otel-utils/otelzap"
	"go.uber.org/zap"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/envelope/keyring"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/connect"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/grant"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/mock"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/oauth"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/vault"
	"github.com/spechtlabs/ai-gateway/pkg/state"
	"github.com/spechtlabs/ai-gateway/pkg/state/mocks"
)

const (
	eva  = "mock:eva"
	ben  = "mock:ben"
	base = "http://gateway.test"
)

// values keeps values in memory.
type values struct{ kept map[string][]byte }

func (kept *values) Put(_ context.Context, key string, value []byte, _ time.Duration) humane.Error {
	kept.kept[key] = value

	return nil
}

func (kept *values) Take(_ context.Context, key string, remove bool) ([]byte, humane.Error) {
	value := kept.kept[key]
	if remove {
		delete(kept.kept, key)
	}

	return value, nil
}

type fixture struct {
	upstream *httptest.Server
	issuer   *mock.Issuer
	entries  *mocks.Vault
	keeper   *grant.Keeper
	flow     *connect.Flow
	values   *values
	recorded []string
}

func (setup *fixture) record(_ context.Context, entry v1alpha1.AuditEntry) {
	setup.recorded = append(setup.recorded, entry.Actor+" "+entry.Target+" "+entry.Details["result"])
}

func newFixture(t *testing.T) *fixture {
	t.Helper()

	setup := &fixture{issuer: mock.NewIssuer(), entries: &mocks.Vault{}, values: &values{kept: map[string][]byte{}}}

	mux := http.NewServeMux()
	setup.issuer.Register(mux)
	setup.issuer.Protect(mux, "/mcp/private", mock.NewModern())
	setup.upstream = httptest.NewServer(mux)
	t.Cleanup(setup.upstream.Close)

	sealer := vault.New(keyring.New("k1", []keyring.Key{{ID: "k1", Secret: bytes.Repeat([]byte{3}, keyring.KeySize)}}))
	authority := oauth.New(setup.upstream.Client(), oauth.WithPlainHTTP(true))

	setup.keeper = grant.New(setup.entries, sealer, map[string]grant.Refresher{"private": authority})
	setup.flow = connect.New(setup.values, setup.entries, sealer, setup.keeper,
		map[string]connect.Server{"private": {URL: setup.upstream.URL + "/mcp/private", Authority: authority}}, base)

	return setup
}

// allow plays the person at the server's consent page.
func (setup *fixture) decide(t *testing.T, address, decision string) url.Values {
	t.Helper()

	browser := setup.upstream.Client()
	browser.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	answer, getErr := browser.Get(address + "&decision=" + decision)
	if getErr != nil {
		t.Fatalf("the consent page: %v", getErr)
	}

	defer func() { _ = answer.Body.Close() }()

	target, _ := url.Parse(answer.Header.Get("Location"))
	if !strings.HasPrefix(target.String(), base+connect.CallbackPath) {
		t.Fatalf("the consent page sent the browser to %q", target)
	}

	return target.Query()
}

func TestConnect(t *testing.T) {
	setup := newFixture(t)
	ctx := t.Context()

	address, startErr := setup.flow.Begin(ctx, eva, "private")
	if startErr != nil {
		t.Fatalf("Start() = %v", startErr)
	}

	server, finishErr := setup.flow.Finish(ctx, eva, setup.decide(t, address, "allow"))
	if finishErr != nil || server != "private" {
		t.Fatalf("Finish() = %q, %v", server, finishErr)
	}

	token, tokenErr := setup.keeper.Token(ctx, eva, "private")
	if subject, valid := setup.issuer.Valid(token); tokenErr != nil || !valid || subject != "octocat" {
		t.Fatalf("Token() = %q, %v, want a token the server accepts", token, tokenErr)
	}

	connections, _ := setup.keeper.Connections(ctx, eva)
	if len(connections) != 1 || len(connections[0].Scopes) != 1 || connections[0].Scopes[0] != "read" {
		t.Fatalf("Connections() = %+v", connections)
	}

	// The second person uses the registration the first one caused.
	second, _ := setup.flow.Begin(ctx, ben, "private")
	if _, secondErr := setup.flow.Finish(ctx, ben, setup.decide(t, second, "allow")); secondErr != nil {
		t.Fatalf("Finish() for the second person = %v", secondErr)
	}

	first, _ := url.Parse(address)
	again, _ := url.Parse(second)

	if first.Query().Get("client_id") != again.Query().Get("client_id") {
		t.Error("the gateway registered itself twice")
	}

	if first.Query().Get("resource") != setup.upstream.URL+"/mcp/private" || first.Query().Get("code_challenge_method") != "S256" {
		t.Errorf("the consent page was asked with %v", first.Query())
	}
}

// TestFinishRefuses is the list of ways a sign-in ends without a token.
// The second case is the attack: somebody starts a sign-in, and gets
// another person to finish it.
func TestFinishRefuses(t *testing.T) {
	cases := []struct {
		name    string
		answer  func(t *testing.T, setup *fixture, address string) url.Values
		as      string
		outcome connect.Outcome
	}{
		{
			name: "a link that was used", as: eva, outcome: connect.Expired,
			answer: func(t *testing.T, setup *fixture, address string) url.Values {
				t.Helper()

				answer := setup.decide(t, address, "allow")
				if _, firstErr := setup.flow.Finish(t.Context(), eva, answer); firstErr != nil {
					t.Fatalf("the first Finish() = %v", firstErr)
				}

				return answer
			},
		},
		{
			name: "a link somebody else started", as: ben, outcome: connect.OtherUser,
			answer: func(t *testing.T, setup *fixture, address string) url.Values {
				t.Helper()

				return setup.decide(t, address, "allow")
			},
		},
		{
			name: "a state the gateway never made", as: eva, outcome: connect.Expired,
			answer: func(*testing.T, *fixture, string) url.Values { return url.Values{"state": {"made-up"}, "code": {"x"}} },
		},
		{
			name: "no state", as: eva, outcome: connect.Expired,
			answer: func(*testing.T, *fixture, string) url.Values { return url.Values{"code": {"x"}} },
		},
		{
			name: "a person who said no", as: eva, outcome: connect.Canceled,
			answer: func(t *testing.T, setup *fixture, address string) url.Values {
				t.Helper()

				return setup.decide(t, address, "deny")
			},
		},
		{
			name: "an answer from another issuer", as: eva, outcome: connect.Refused,
			answer: func(t *testing.T, setup *fixture, address string) url.Values {
				t.Helper()

				answer := setup.decide(t, address, "allow")
				answer.Set("iss", "https://evil.example")

				return answer
			},
		},
		{
			name: "a code that is not the server's", as: eva, outcome: connect.Refused,
			answer: func(t *testing.T, setup *fixture, address string) url.Values {
				t.Helper()

				answer := setup.decide(t, address, "allow")
				answer.Set("code", "made-up")

				return answer
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setup := newFixture(t)

			address, startErr := setup.flow.Begin(t.Context(), eva, "private")
			if startErr != nil {
				t.Fatalf("Start() = %v", startErr)
			}

			answer := tc.answer(t, setup, address)
			before, _ := setup.keeper.Connections(t.Context(), tc.as)
			_, finishErr := setup.flow.Finish(t.Context(), tc.as, answer)

			var stopped *connect.StoppedError
			if !errors.As(finishErr, &stopped) || stopped.Outcome != tc.outcome {
				t.Fatalf("Finish() = %v, want the outcome %q", finishErr, tc.outcome)
			}

			after, _ := setup.keeper.Connections(t.Context(), tc.as)
			if len(after) != len(before) {
				t.Fatalf("a refused sign-in changed the connections from %+v to %+v", before, after)
			}

			// Whatever went wrong, the state is gone.
			if len(setup.values.kept) != 0 && tc.name != "a state the gateway never made" && tc.name != "no state" {
				t.Errorf("%d states are left", len(setup.values.kept))
			}
		})
	}
}

func TestStartForAnUnknownServer(t *testing.T) {
	setup := newFixture(t)

	if _, startErr := setup.flow.Begin(t.Context(), eva, "docs"); startErr == nil {
		t.Fatal("Start() for a server nobody signs in to worked")
	}
}

// TestEndpointsStayWhereTheyWere: what the gateway found at the first
// sign-in is what it uses afterwards, whatever the server says later.
func TestEndpointsStayWhereTheyWere(t *testing.T) {
	setup := newFixture(t)

	first, _ := setup.flow.Begin(t.Context(), eva, "private")

	entry, found, _ := setup.entries.Vaulted(t.Context(), state.KindClient, "", "private")
	if !found || entry.Issuer != setup.upstream.URL || strings.Contains(entry.Sealed, "secret-of") {
		t.Fatalf("the registration is stored as %+v", entry)
	}

	// The server is gone. A sign-in still starts, at the same place.
	setup.upstream.Close()

	second, startErr := setup.flow.Begin(t.Context(), ben, "private")
	if startErr != nil || strings.Split(first, "?")[0] != strings.Split(second, "?")[0] {
		t.Fatalf("Start() with the server gone = %q, %v", second, startErr)
	}
}

func TestCallback(t *testing.T) {
	setup := newFixture(t)
	who := ""
	logger := otelzap.New(zap.NewNop())

	mux := http.NewServeMux()
	connect.NewHandler(setup.flow, func(*http.Request) (string, bool) { return who, who != "" },
		connect.WithPrefix("/aigw"), connect.WithLogger(logger), connect.WithRecord(setup.record)).Register(mux)

	address, _ := setup.flow.Begin(t.Context(), eva, "private")
	answer := setup.decide(t, address, "allow")

	call := func() *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, connect.CallbackPath+"?"+answer.Encode(), nil))

		return recorder
	}

	// Without a session the browser signs in and comes back with the
	// same answer, which is still good.
	signIn := call()
	target, _ := url.Parse(signIn.Header().Get("Location"))

	if signIn.Code != http.StatusSeeOther || target.Path != "/aigw/auth/login" || !strings.HasPrefix(target.Query().Get("return"), "/aigw/auth/mcp/callback?") {
		t.Fatalf("without a session: %d to %q", signIn.Code, target)
	}

	who = eva
	done := call()
	target, _ = url.Parse(done.Header().Get("Location"))

	if target.Path != "/aigw/ui/tools/connected" || target.Query().Get("result") != "connected" || target.Query().Get("server") != "private" {
		t.Fatalf("after the sign-in: %d to %q", done.Code, target)
	}

	if done.Header().Get("Cache-Control") != "no-store" || done.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Errorf("the callback's headers are %v", done.Header())
	}

	again := call()
	target, _ = url.Parse(again.Header().Get("Location"))

	if target.Query().Get("result") != "expired" {
		t.Fatalf("a second use went to %q", target)
	}

	// The sign-in is in the audit log once. The link that ran out isn't.
	if len(setup.recorded) != 1 || setup.recorded[0] != eva+" private connected" {
		t.Fatalf("the audit log got %v", setup.recorded)
	}

	document := httptest.NewRecorder()
	mux.ServeHTTP(document, httptest.NewRequest(http.MethodGet, connect.DocumentPath, nil))

	if !strings.Contains(document.Body.String(), `"redirect_uris":["http://gateway.test/auth/mcp/callback"]`) {
		t.Errorf("the client metadata is %s", document.Body)
	}
}
