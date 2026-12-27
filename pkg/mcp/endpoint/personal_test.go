package endpoint_test

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spechtlabs/go-otel-utils/otelzap"
	"go.uber.org/zap"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/envelope/keyring"
	"github.com/spechtlabs/ai-gateway/pkg/guard/policy/policytest"
	"github.com/spechtlabs/ai-gateway/pkg/identity"
	identitymocks "github.com/spechtlabs/ai-gateway/pkg/identity/mocks"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/access"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/connect"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/dial"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/endpoint"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/grant"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/mock"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/oauth"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/rpc"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/upstream"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/vault"
	"github.com/spechtlabs/ai-gateway/pkg/state/mocks"
)

// memory keeps the states of sign-ins.
type memory map[string][]byte

func (kept memory) Put(_ context.Context, key string, value []byte, _ time.Duration) humane.Error {
	kept[key] = value

	return nil
}

func (kept memory) Take(_ context.Context, key string, _ bool) ([]byte, humane.Error) {
	value := kept[key]
	delete(kept, key)

	return value, nil
}

// personal is a gateway in front of servers people sign in to themselves,
// one of each revision, behind one fake authorization server.
type personal struct {
	stack
	issuer   *mock.Issuer
	upstream *httptest.Server
	flow     *connect.Flow
	keeper   *grant.Keeper
}

func newPersonal(t *testing.T) *personal {
	t.Helper()

	built := &personal{issuer: mock.NewIssuer()}
	built.modern, built.legacy = mock.NewModern(), mock.NewLegacy()

	behind := http.NewServeMux()
	built.issuer.Register(behind)
	built.issuer.Protect(behind, "/mcp/modern", built.modern)
	built.issuer.Protect(behind, "/mcp/legacy", built.legacy)
	built.upstream = httptest.NewServer(behind)

	doer := dial.NewClient(dial.WithPrivate(true))
	authority := oauth.New(doer, oauth.WithPlainHTTP(true))
	sealer := vault.New(keyring.New("k1", []keyring.Key{{ID: "k1", Secret: bytes.Repeat([]byte{5}, keyring.KeySize)}}))
	entries := &mocks.Vault{}

	built.keeper = grant.New(entries, sealer, map[string]grant.Refresher{"modern": authority, "legacy": authority})
	built.flow = connect.New(memory{}, entries, sealer, built.keeper, map[string]connect.Server{
		"modern": {URL: built.upstream.URL + "/mcp/modern", Authority: authority},
		"legacy": {URL: built.upstream.URL + "/mcp/legacy", Authority: authority},
	}, "https://gateway.example")

	servers := map[string]endpoint.Server{}
	for _, key := range []string{"modern", "legacy"} {
		servers[key] = endpoint.Server{
			Client: upstream.New(key, built.upstream.URL+"/mcp/"+key, doer, upstream.WithGrants(built.keeper)), Title: "Tracker", Personal: true,
		}
	}

	verifier := &identitymocks.Verifier{Principals: map[string]identity.Principal{evaToken: {ID: "mock:eva"}, benToken: {ID: "mock:ben"}}}

	mux := http.NewServeMux()
	endpoint.New(verifier, servers, access.New(config.MCP{}, policytest.Engine(t, policytest.Everyone)), otelzap.New(zap.NewNop()), endpoint.WithDashboard("https://gateway.example/")).Register(mux)
	built.gateway = httptest.NewServer(mux)

	t.Cleanup(func() {
		built.gateway.Close()
		built.upstream.Close()
	})

	return built
}

// connect plays a person who gives their consent, as the account `as`.
func (built *personal) connect(t *testing.T, user, server, as string) {
	t.Helper()

	address, startErr := built.flow.Begin(t.Context(), user, server)
	if startErr != nil {
		t.Fatalf("Start() = %v", startErr)
	}

	browser := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

	page, getErr := browser.Get(address + "&decision=allow&as=" + as)
	if getErr != nil {
		t.Fatalf("the consent page: %v", getErr)
	}

	_ = page.Body.Close()

	back, _ := url.Parse(page.Header.Get("Location"))
	if _, finishErr := built.flow.Finish(t.Context(), user, back.Query()); finishErr != nil {
		t.Fatalf("Finish() = %v", finishErr)
	}
}

func (built *personal) whoami(t *testing.T, server, token string) (int, string) {
	t.Helper()

	header, body := modernHeader(rpc.MethodToolsCall), modernBody(rpc.MethodToolsCall, `"name":"whoami","arguments":{}`)
	header[rpc.HeaderName] = "whoami"

	status, _, content := built.send(t, server, token, header, body)

	return status, string(content)
}

// TestBeforeAPersonConnects: a server nobody has signed in to yet looks
// like a working server with one tool, and every answer carries the link.
func TestBeforeAPersonConnects(t *testing.T) {
	built := newPersonal(t)
	link := "https://gateway.example/ui/tools/connect?server=modern"

	cases := []struct {
		name   string
		method string
		params string
		wants  []string
	}{
		{name: "discover", method: rpc.MethodDiscover, wants: []string{`"supportedVersions":["2026-07-28"]`, `"tools":{"listChanged":true}`, link, `"ttlMs":5000`, `"title":"Tracker"`}},
		{name: "the tool list", method: rpc.MethodToolsList, wants: []string{`"name":"connect"`, link, `"resultType":"complete"`, `"ttlMs":5000`}},
		{name: "the connect tool", method: rpc.MethodToolsCall, params: `"name":"connect","arguments":{}`, wants: []string{link, `"isError":false`, "aigw mcp connect modern"}},
		{name: "another tool", method: rpc.MethodToolsCall, params: `"name":"whoami","arguments":{}`, wants: []string{link, `"isError":true`, "haven't connected Tracker"}},
		{name: "prompts", method: rpc.MethodPromptsList, wants: []string{`"prompts":[]`}},
		{name: "resources", method: rpc.MethodResourcesList, wants: []string{`"resources":[]`}},
		{name: "something else", method: rpc.MethodResourcesRead, params: `"uri":"x://y"`, wants: []string{`"error"`, "ui/tools/connect"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			status, _, content := built.send(t, "modern", evaToken, modernHeader(tc.method), modernBody(tc.method, tc.params))
			// JSON writes the link's `&` and `?` as they are, apart from
			// the ones Go escapes for HTML.
			text := strings.NewReplacer(`\u0026`, "&", `\n`, " ").Replace(string(content))

			if status != http.StatusOK {
				t.Fatalf("status %d with %s, want 200: a client gives up on a server that answers an error", status, text)
			}

			for _, want := range tc.wants {
				if !strings.Contains(text, want) {
					t.Errorf("the answer lacks %q:\n%s", want, text)
				}
			}
		})
	}

	// A client of the older revisions gets a session and the same tool.
	session := built.initialize(t, "legacy")

	status, _, content := built.send(t, "legacy", evaToken, map[string]string{rpc.HeaderSession: session, rpc.HeaderVersion: rpc.Latest},
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	if status != http.StatusOK || !strings.Contains(string(content), `"name":"connect"`) || strings.Contains(string(content), "resultType") {
		t.Fatalf("the older client got %d %s", status, content)
	}

	if len(built.modern.Received())+len(built.legacy.Received()) != 0 {
		t.Error("a server was called for a person without a sign-in")
	}
}

// TestEveryPersonCallsAsThemselves is the point of the vault: two people
// use one server through one gateway, and the server sees two accounts.
func TestEveryPersonCallsAsThemselves(t *testing.T) {
	for _, server := range []string{"modern", "legacy"} {
		t.Run(server, func(t *testing.T) {
			built := newPersonal(t)

			built.connect(t, "mock:eva", server, "eva-at-tracker")
			built.connect(t, "mock:ben", server, "ben-at-tracker")

			for token, account := range map[string]string{evaToken: "eva-at-tracker", benToken: "ben-at-tracker"} {
				status, answer := built.whoami(t, server, token)
				if status != http.StatusOK || !strings.Contains(answer, "Bearer mcp-access-"+account) {
					t.Fatalf("%s called as %s (status %d), want the account %s", token, answer, status, account)
				}

				if strings.Contains(answer, token) {
					t.Fatalf("the server saw the gateway's own token: %s", answer)
				}
			}
		})
	}
}

// TestATokenThatEndsEarly: the server refuses a token the gateway took for
// good. The call goes through with the next one, and the client notices
// nothing.
func TestATokenThatEndsEarly(t *testing.T) {
	built := newPersonal(t)
	built.connect(t, "mock:eva", "modern", "eva")

	_, first := built.whoami(t, "modern", evaToken)

	built.issuer.Expire()

	status, second := built.whoami(t, "modern", evaToken)
	if status != http.StatusOK || !strings.Contains(second, "Bearer mcp-access-eva") || first == second {
		t.Fatalf("after the token ended: %d %s (before: %s)", status, second, first)
	}

	if requests := built.issuer.Requests(); len(requests) != 2 || requests[1] != "refresh_token" {
		t.Fatalf("the authorization server was asked for %v, want one code and one refresh", requests)
	}
}

// TestASignInTheServerTookAway: the person removed the gateway at the
// server. They get the link again, and not an error.
func TestASignInTheServerTookAway(t *testing.T) {
	built := newPersonal(t)
	built.connect(t, "mock:eva", "modern", "eva")
	built.issuer.End()

	status, answer := built.whoami(t, "modern", evaToken)
	if status != http.StatusOK || !strings.Contains(answer, "sign-in at Tracker has ended") || !strings.Contains(answer, "ui/tools/connect?server=modern") {
		t.Fatalf("after the server took the sign-in away: %d %s", status, answer)
	}

	connections, _ := built.keeper.Connections(t.Context(), "mock:eva")
	if len(connections) != 1 || !connections[0].Lost {
		t.Fatalf("Connections() = %+v, want one lost sign-in", connections)
	}

	// Connecting again is all it takes.
	built.connect(t, "mock:eva", "modern", "eva")

	if status, answer = built.whoami(t, "modern", evaToken); status != http.StatusOK || !strings.Contains(answer, "Bearer mcp-access-eva") {
		t.Fatalf("after connecting again: %d %s", status, answer)
	}
}

// TestAnAuthorizationServerThatForgotTheGateway: some authorization
// servers delete clients that registered themselves. The sign-ins made
// with such a client can't be renewed, so the person gets the link again,
// and the next consent registers the gateway anew.
func TestAnAuthorizationServerThatForgotTheGateway(t *testing.T) {
	built := newPersonal(t)
	built.connect(t, "mock:eva", "modern", "eva")

	built.issuer.Forget()
	built.issuer.Expire()

	status, answer := built.whoami(t, "modern", evaToken)
	if status != http.StatusOK || !strings.Contains(answer, "sign-in at Tracker has ended") {
		t.Fatalf("after the authorization server forgot the client: %d %s", status, answer)
	}

	built.connect(t, "mock:eva", "modern", "eva")

	if status, answer = built.whoami(t, "modern", evaToken); status != http.StatusOK || !strings.Contains(answer, "Bearer mcp-access-eva") {
		t.Fatalf("after connecting again: %d %s", status, answer)
	}

	// The refresh in between was refused before the issuer looked at it.
	if requests := built.issuer.Requests(); !slices.Equal(requests, []string{"authorization_code", "authorization_code"}) {
		t.Fatalf("the authorization server was asked for %v", requests)
	}
}

func TestDisconnectEndsTheCalls(t *testing.T) {
	built := newPersonal(t)
	built.connect(t, "mock:eva", "modern", "eva")

	if revoked, disconnectErr := built.keeper.Disconnect(t.Context(), "mock:eva", "modern"); !revoked || disconnectErr != nil {
		t.Fatalf("Disconnect() = %v, %v", revoked, disconnectErr)
	}

	if _, answer := built.whoami(t, "modern", evaToken); !strings.Contains(answer, "haven't connected Tracker") {
		t.Fatalf("after Disconnect the call answered %s", answer)
	}

	if built.issuer.Revoked() != 1 {
		t.Errorf("the server was told of %d revocations, want 1", built.issuer.Revoked())
	}
}
