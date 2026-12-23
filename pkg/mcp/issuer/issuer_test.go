package issuer_test

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/identity"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/issuer"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/issuer/mocks"
)

const (
	gateway  = "https://ai.example.com"
	editorID = "https://editor.example/oauth/client.json"
	callback = "http://127.0.0.1:33418/callback"
	verifier = "a-secret-only-the-client-has-0123456789-0123456789"
)

var noon = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

// documents answers for the addresses of client metadata documents.
type documents map[string]string

func (served documents) Do(request *http.Request) (*http.Response, error) { //nolint:golint-sl,nolintlint // The signature of issuer.Doer.
	body, known := served[request.URL.String()]
	if !known {
		return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(strings.NewReader(""))}, nil
	}

	if target, isRedirect := strings.CutPrefix(body, "redirect:"); isRedirect {
		return &http.Response{StatusCode: http.StatusFound, Header: http.Header{"Location": {target}}, Body: io.NopCloser(strings.NewReader(""))}, nil
	}

	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func editorDocument() string {
	return `{"client_id":"` + editorID + `","client_name":"Editor","redirect_uris":["http://127.0.0.1/callback","https://editor.example/redirect"],"token_endpoint_auth_method":"none"}`
}

type bench struct {
	server  *issuer.Server
	checker *issuer.Checker
	grants  *mocks.Grants
	values  *mocks.Values
	audit   []v1alpha1.AuditEntry
	now     time.Time
	blocked map[string]string
	gone    map[string]bool
	denied  map[string]bool
}

func newBench(t testing.TB, options ...issuer.Option) *bench {
	t.Helper()

	made := &bench{now: noon, blocked: map[string]string{}, gone: map[string]bool{}, denied: map[string]bool{}, grants: mocks.NewGrants()}
	clock := func() time.Time { return made.now }
	made.values = mocks.NewValues(clock)

	clients := issuer.NewClients([]issuer.Client{{ID: "terminal", Name: "Terminal", Redirects: []string{"http://localhost/oauth/callback"}}},
		issuer.WithDocuments(documents{editorID: editorDocument()}), issuer.WithRegistered(made.grants), issuer.WithClientsClock(clock))

	all := append([]issuer.Option{
		issuer.WithClock(clock),
		issuer.WithBlocked(func() map[string]string { return made.blocked }),
		issuer.WithAccess(func(principal identity.Principal, server string) bool { return !made.denied[principal.ID+"/"+server] }),
		issuer.WithDirectory(func(principal identity.Principal) (identity.Principal, humane.Error) {
			if made.gone[principal.ID] {
				return principal, humane.Wrap(identity.ErrDeactivated, "Your account is disabled.", "Ask an administrator.")
			}

			return principal, nil
		}),
		issuer.WithRecord(func(_ context.Context, entry v1alpha1.AuditEntry) { made.audit = append(made.audit, entry) }),
	}, options...)

	made.server = issuer.New(gateway, []string{"github", "linear"}, clients, made.values, made.grants, all...)
	made.checker = issuer.NewChecker(made.values, clock)

	return made
}

func challenge(secret string) string {
	sum := sha256.Sum256([]byte(secret))

	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// asked is a request as a well-behaved client sends it.
func asked(changes ...string) url.Values {
	query := url.Values{
		"client_id": {editorID}, "redirect_uri": {callback}, "response_type": {"code"}, "state": {"xyz"},
		"code_challenge": {challenge(verifier)}, "code_challenge_method": {"S256"}, "resource": {gateway + "/mcp/github"},
	}

	for index := 0; index+1 < len(changes); index += 2 {
		if changes[index+1] == "" {
			query.Del(changes[index])

			continue
		}

		query.Set(changes[index], changes[index+1])
	}

	return query
}

var eva = issuer.Person{ID: "entra:eva", Name: "Eva Example", Issuer: "entra", Groups: []string{"engineering"}}

// code runs a request up to the code the client gets.
func (made *bench) code(t testing.TB, query url.Values) string {
	t.Helper()

	request, beginErr := made.server.Begin(t.Context(), query)
	if beginErr != nil {
		t.Fatalf("the request was refused: %s", beginErr.Display())
	}

	back, decideErr := made.server.Decide(t.Context(), request.ID, eva, eva.Principal(), true)
	if decideErr != nil {
		t.Fatalf("the answer was refused: %s", decideErr.Display())
	}

	address, parseErr := url.Parse(back)
	if parseErr != nil {
		t.Fatal(parseErr)
	}

	if got := address.Query().Get("iss"); got != gateway {
		t.Errorf("the answer names the issuer %q, want %q", got, gateway)
	}

	if got := address.Query().Get("state"); got != query.Get("state") {
		t.Errorf("the answer has the state %q, want %q", got, query.Get("state"))
	}

	if !strings.HasPrefix(back, query.Get("redirect_uri")) {
		t.Errorf("the browser goes to %q, want the address the client asked for", back)
	}

	return address.Query().Get("code")
}

func exchange(code string, changes ...string) url.Values {
	form := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "client_id": {editorID}, "redirect_uri": {callback}, "code_verifier": {verifier}}

	for index := 0; index+1 < len(changes); index += 2 {
		form.Set(changes[index], changes[index+1])
	}

	return form
}

// signIn runs the whole flow and returns the tokens.
func (made *bench) signIn(t testing.TB) issuer.Tokens {
	t.Helper()

	tokens, tokenErr := made.server.Token(t.Context(), exchange(made.code(t, asked())))
	if tokenErr != nil {
		t.Fatalf("the code was refused: %s", tokenErr.Display())
	}

	return tokens
}

func (made *bench) works(t *testing.T, access string) bool {
	t.Helper()

	_, _, checkErr := made.checker.Check(t.Context(), access, "github")

	return checkErr == nil
}

func problemOf(t *testing.T, err humane.Error) *issuer.Problem {
	t.Helper()

	var problem *issuer.Problem
	if !errors.As(err, &problem) {
		t.Fatalf("got %v, want a refusal in the words of OAuth", err)
	}

	return problem
}

func TestASignInGivesATokenForOneServer(t *testing.T) {
	t.Parallel()

	made := newBench(t)
	tokens := made.signIn(t)

	if !strings.HasPrefix(tokens.Access, issuer.AccessPrefix) || !strings.HasPrefix(tokens.Refresh, issuer.RefreshPrefix) || tokens.ExpiresIn != 3600 || tokens.Type != "Bearer" {
		t.Errorf("got %+v, want tokens of the gateway that last an hour", tokens)
	}

	principal, client, checkErr := made.checker.Check(t.Context(), tokens.Access, "github")
	if checkErr != nil || principal.ID != eva.ID || client != "Editor" || !principal.InAny([]string{"engineering"}) {
		t.Errorf("the token stands for %+v with %q (%v), want Eva with her groups and the client's name", principal, client, checkErr)
	}

	// A server that gets hold of a token must not be able to use it at
	// the next one.
	if _, _, otherErr := made.checker.Check(t.Context(), tokens.Access, "linear"); !errors.Is(otherErr, issuer.ErrOtherServer) {
		t.Errorf("the token of one server at another: %v, want a refusal", otherErr)
	}

	made.now = noon.Add(issuer.AccessLifetime + time.Second)

	if made.works(t, tokens.Access) {
		t.Error("the token works after an hour")
	}

	if len(made.audit) != 1 || made.audit[0].Action != issuer.ActionAllow || made.audit[0].Actor != eva.ID || made.audit[0].Details["server"] != "github" {
		t.Errorf("the audit log has %+v, want one entry for Eva's yes", made.audit)
	}
}

func TestRequestsThatAreRefused(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		query  url.Values
		person bool
		code   string
	}{
		{name: "a client nobody knows", query: asked("client_id", "made-up"), person: true},
		{name: "a document at an address without a path", query: asked("client_id", "https://editor.example/"), person: true},
		{name: "a document over plain HTTP", query: asked("client_id", "http://editor.example/oauth/client.json"), person: true},
		{name: "a redirect address the client never registered", query: asked("redirect_uri", "https://attacker.example/callback"), person: true},
		{name: "a registered address with something added", query: asked("redirect_uri", "https://editor.example/redirect/../../evil"), person: true},
		{name: "a registered host as a prefix", query: asked("redirect_uri", "https://editor.example.attacker.example/redirect"), person: true},
		{name: "loopback with another path", query: asked("redirect_uri", "http://127.0.0.1:9/other"), person: true},
		{name: "no redirect address", query: asked("redirect_uri", ""), person: true},
		{name: "no challenge", query: asked("code_challenge", ""), code: "invalid_request"},
		{name: "a challenge that is the secret itself", query: asked("code_challenge_method", "plain"), code: "invalid_request"},
		{name: "no challenge method", query: asked("code_challenge_method", ""), code: "invalid_request"},
		{name: "a token instead of a code", query: asked("response_type", "token"), code: "unsupported_response_type"},
		{name: "no resource", query: asked("resource", ""), code: "invalid_target"},
		{name: "a resource elsewhere", query: asked("resource", "https://other.example/mcp/github"), code: "invalid_target"},
		{name: "a server the gateway doesn't have", query: asked("resource", gateway+"/mcp/nothing"), code: "invalid_target"},
		{name: "a state without end", query: asked("state", strings.Repeat("x", 3000)), code: "invalid_request"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			made := newBench(t)

			request, beginErr := made.server.Begin(t.Context(), tc.query)
			if beginErr == nil {
				t.Fatal("the request was accepted")
			}

			if tc.person {
				if _, forPerson := errors.AsType[*issuer.UnknownClientError](beginErr); !forPerson {
					t.Fatalf("got %v, want an error for the person: the browser must not be sent anywhere", beginErr)
				}

				return
			}

			problem := problemOf(t, beginErr)
			if problem.Code != tc.code {
				t.Errorf("got the code %q, want %q", problem.Code, tc.code)
			}

			back, parseErr := url.Parse(made.server.Refusal(request, problem))
			if parseErr != nil || !strings.HasPrefix(back.String(), callback) || back.Query().Get("error") != tc.code || back.Query().Get("iss") != gateway {
				t.Errorf("the refusal goes to %q, want the client's own address with the code and the issuer", back)
			}
		})
	}
}

func TestTheResourceMayBeSpelledWithASlash(t *testing.T) {
	t.Parallel()

	made := newBench(t)

	request, beginErr := made.server.Begin(t.Context(), asked("resource", "HTTPS://AI.example.com/mcp/github/"))
	if beginErr != nil || request.Server != "github" {
		t.Errorf("got the server %q (%v), want github", request.Server, beginErr)
	}
}

func TestCodesThatAreRefused(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		form func(code string) url.Values
		code string
	}{
		{name: "the wrong secret", form: func(code string) url.Values { return exchange(code, "code_verifier", strings.Repeat("b", 50)) }, code: "invalid_grant"},
		{name: "no secret", form: func(code string) url.Values { return exchange(code, "code_verifier", "") }, code: "invalid_grant"},
		{name: "another client", form: func(code string) url.Values { return exchange(code, "client_id", "terminal") }, code: "invalid_grant"},
		{name: "another redirect address", form: func(code string) url.Values { return exchange(code, "redirect_uri", "http://127.0.0.1:1/callback") }, code: "invalid_grant"},
		{name: "another server", form: func(code string) url.Values { return exchange(code, "resource", gateway+"/mcp/linear") }, code: "invalid_target"},
		{name: "a made-up code", form: func(string) url.Values { return exchange("aigw_ac_made-up") }, code: "invalid_grant"},
		{name: "a code of somebody else's making", form: func(string) url.Values { return exchange("4/0AfJohXn") }, code: "invalid_grant"},
		{name: "another grant type", form: func(code string) url.Values { return exchange(code, "grant_type", "password") }, code: "unsupported_grant_type"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			made := newBench(t)

			_, tokenErr := made.server.Token(t.Context(), tc.form(made.code(t, asked())))
			if tokenErr == nil {
				t.Fatal("the code was accepted")
			}

			if problem := problemOf(t, tokenErr); problem.Code != tc.code {
				t.Errorf("got the code %q, want %q", problem.Code, tc.code)
			}

			if made.grants.Count() != 0 {
				t.Error("a grant exists after a refused code")
			}
		})
	}
}

func TestACodeWorksOnceAndASecondUseEndsWhatTheFirstGot(t *testing.T) {
	t.Parallel()

	made := newBench(t)
	code := made.code(t, asked())

	tokens, firstErr := made.server.Token(t.Context(), exchange(code))
	if firstErr != nil {
		t.Fatal(firstErr.Display())
	}

	if _, secondErr := made.server.Token(t.Context(), exchange(code)); secondErr == nil || problemOf(t, secondErr).Code != "invalid_grant" {
		t.Errorf("the second use: %v, want invalid_grant", secondErr)
	}

	if made.works(t, tokens.Access) || made.grants.Count() != 0 {
		t.Error("the tokens of the first use still work after the code was seen twice")
	}

	made.now = noon.Add(2 * time.Minute)

	if _, lateErr := made.server.Token(t.Context(), exchange(made.codeAt(t, noon))); lateErr == nil {
		t.Error("a code works after more than a minute")
	}
}

// codeAt gets a code at one time and returns to the present.
func (made *bench) codeAt(t *testing.T, at time.Time) string {
	t.Helper()

	present := made.now
	made.now = at

	defer func() { made.now = present }()

	return made.code(t, asked())
}

func TestThePersonsAnswer(t *testing.T) {
	t.Parallel()

	made := newBench(t)

	request, beginErr := made.server.Begin(t.Context(), asked())
	if beginErr != nil {
		t.Fatal(beginErr.Display())
	}

	pending, pendingErr := made.server.Pending(t.Context(), request.ID)
	if pendingErr != nil || pending.Client.Name != "Editor" || pending.RedirectHost() != "this computer" || pending.Server != "github" {
		t.Errorf("the consent page gets %+v (%v), want the client, where the browser goes and the server", pending, pendingErr)
	}

	back, denyErr := made.server.Decide(t.Context(), request.ID, eva, eva.Principal(), false)
	if denyErr != nil || !strings.Contains(back, "error=access_denied") || strings.Contains(back, "code=") {
		t.Errorf("a no leads to %q (%v), want access_denied and no code", back, denyErr)
	}

	// Somebody who gets the address of the page later can't answer again.
	if _, againErr := made.server.Decide(t.Context(), request.ID, eva, eva.Principal(), true); !errors.Is(againErr, issuer.ErrNoRequest) {
		t.Errorf("a second answer: %v, want that the request is closed", againErr)
	}

	made.denied[eva.ID+"/github"] = true

	other, _ := made.server.Begin(t.Context(), asked())
	if _, deniedErr := made.server.Decide(t.Context(), other.ID, eva, eva.Principal(), true); !errors.Is(deniedErr, issuer.ErrNotAllowed) {
		t.Errorf("a yes for a server the person may not use: %v, want a refusal", deniedErr)
	}

	delete(made.denied, eva.ID+"/github")

	made.blocked[eva.ID] = "left"

	blocked, _ := made.server.Begin(t.Context(), asked())
	if _, blockedErr := made.server.Decide(t.Context(), blocked.ID, eva, eva.Principal(), true); !errors.Is(blockedErr, issuer.ErrNotAllowed) {
		t.Errorf("a yes of somebody who is blocked: %v, want a refusal", blockedErr)
	}

	delete(made.blocked, eva.ID)

	late, _ := made.server.Begin(t.Context(), asked())
	made.now = noon.Add(11 * time.Minute)

	if _, lateErr := made.server.Decide(t.Context(), late.ID, eva, eva.Principal(), true); !errors.Is(lateErr, issuer.ErrNoRequest) {
		t.Errorf("an answer after eleven minutes: %v, want that the request is closed", lateErr)
	}

	failed, _ := made.server.Failed(t.Context(), "The gateway doesn't know this client.")
	if shown, _ := made.server.Pending(t.Context(), failed); shown.Problem == "" {
		t.Error("the page gets no reason for a request that can't be answered")
	}

	if _, failedErr := made.server.Decide(t.Context(), failed, eva, eva.Principal(), true); failedErr == nil {
		t.Error("a request that can't be answered was answered")
	}
}

func refreshWith(token string) url.Values {
	return url.Values{"grant_type": {"refresh_token"}, "refresh_token": {token}, "client_id": {editorID}}
}

func TestRenewing(t *testing.T) {
	t.Parallel()

	made := newBench(t)
	first := made.signIn(t)

	made.now = noon.Add(50 * time.Minute)

	second, renewErr := made.server.Token(t.Context(), refreshWith(first.Refresh))
	if renewErr != nil {
		t.Fatal(renewErr.Display())
	}

	if second.Refresh == first.Refresh || !made.works(t, second.Access) {
		t.Error("renewing gave no new pair that works")
	}

	// A second process of the same client that renews a moment later
	// with the token it still holds gets a pair of its own.
	made.now = made.now.Add(30 * time.Second)

	sibling, siblingErr := made.server.Token(t.Context(), refreshWith(first.Refresh))
	if siblingErr != nil || !made.works(t, sibling.Access) {
		t.Fatalf("the second process inside the minute: %v, want tokens", siblingErr)
	}

	if _, bothErr := made.server.Token(t.Context(), refreshWith(second.Refresh)); bothErr != nil {
		t.Errorf("the first process lost its sign-in to the second: %v", bothErr)
	}

	// After the minute, the old token in anybody's hands ends it all.
	made.now = made.now.Add(2 * time.Minute)

	if _, replayErr := made.server.Token(t.Context(), refreshWith(first.Refresh)); replayErr == nil || problemOf(t, replayErr).Code != "invalid_grant" {
		t.Errorf("an old refresh token: %v, want invalid_grant", replayErr)
	}

	if made.grants.Count() != 0 || made.works(t, sibling.Access) || made.works(t, second.Access) {
		t.Error("tokens of the grant still work after a refresh token was used a second time")
	}

	if _, afterErr := made.server.Token(t.Context(), refreshWith(sibling.Refresh)); afterErr == nil {
		t.Error("the grant can still be renewed")
	}
}

func TestWhatEndsAGrantAtRenewal(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		arrange func(made *bench, form url.Values)
	}{
		{name: "the person is blocked", arrange: func(made *bench, _ url.Values) { made.blocked[eva.ID] = "left" }},
		{name: "the identity provider no longer has them", arrange: func(made *bench, _ url.Values) { made.gone[eva.ID] = true }},
		{name: "they may no longer use the server", arrange: func(made *bench, _ url.Values) { made.denied[eva.ID+"/github"] = true }},
		{name: "the grant is as old as it may get", arrange: func(made *bench, _ url.Values) { made.now = noon.Add(issuer.DefaultKeep) }},
		{name: "another client sends the token", arrange: func(_ *bench, form url.Values) { form.Set("client_id", "terminal") }},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			made := newBench(t)
			tokens := made.signIn(t)
			form := refreshWith(tokens.Refresh)

			tc.arrange(made, form)

			if _, renewErr := made.server.Token(t.Context(), form); renewErr == nil || problemOf(t, renewErr).Code != "invalid_grant" {
				t.Fatalf("got %v, want invalid_grant", renewErr)
			}

			if made.grants.Count() != 0 {
				t.Error("the grant is still there")
			}

			if last := made.audit[len(made.audit)-1]; last.Action != issuer.ActionRevoke || last.Details["reason"] == "" {
				t.Errorf("the audit log ends with %+v, want the end of the grant with its reason", last)
			}
		})
	}
}

func unreachable() humane.Error { return humane.New("Postgres is away.", "Wait.") }

func TestAnOutageOfTheDatabaseKeepsTheSignIn(t *testing.T) {
	t.Parallel()

	made := newBench(t)
	tokens := made.signIn(t)

	made.grants.Problem = unreachable()

	_, renewErr := made.server.Token(t.Context(), refreshWith(tokens.Refresh))

	var problem *issuer.Problem
	if renewErr == nil || errors.As(renewErr, &problem) {
		t.Errorf("got %v, want an error that is no refusal: a client drops its tokens on invalid_grant", renewErr)
	}
}

func TestSigningOut(t *testing.T) {
	t.Parallel()

	for _, which := range []string{"access", "refresh"} {
		t.Run(which, func(t *testing.T) {
			t.Parallel()

			made := newBench(t)
			tokens := made.signIn(t)

			token := tokens.Access
			if which == "refresh" {
				token = tokens.Refresh
			}

			if revokeErr := made.server.Revoke(t.Context(), token); revokeErr != nil {
				t.Fatal(revokeErr.Display())
			}

			if made.works(t, tokens.Access) || made.grants.Count() != 0 {
				t.Error("the grant outlived the sign-out")
			}

			if revokeErr := made.server.Revoke(t.Context(), "something else"); revokeErr != nil {
				t.Errorf("an unknown token: %v, want no error", revokeErr)
			}
		})
	}
}

func TestEndingAGrantIsForItsOwner(t *testing.T) {
	t.Parallel()

	made := newBench(t)
	tokens := made.signIn(t)

	grants, _ := made.server.Grants(t.Context(), eva.ID)
	if len(grants) != 1 || grants[0].ClientName != "Editor" || grants[0].Server != "github" {
		t.Fatalf("Eva's grants are %+v, want the one for the editor", grants)
	}

	if _, found, _ := made.server.End(t.Context(), grants[0].ID, "entra:ben", "entra:ben", "they asked"); found {
		t.Error("somebody else ended Eva's grant")
	}

	if _, found, endErr := made.server.End(t.Context(), grants[0].ID, eva.ID, eva.ID, "they asked"); !found || endErr != nil || made.works(t, tokens.Access) {
		t.Errorf("Eva could not end her own grant (%v)", endErr)
	}
}

func TestClientsThatDescribeThemselves(t *testing.T) {
	t.Parallel()

	const address = "https://tool.example/client.json"

	cases := []struct {
		name     string
		document string
		want     string
	}{
		{name: "as it should be", document: `{"client_id":"` + address + `","client_name":"Tool","redirect_uris":["http://localhost/cb"]}`},
		{name: "somebody else's document", document: editorDocument(), want: "names another client"},
		{name: "with a secret", document: `{"client_id":"` + address + `","redirect_uris":["http://localhost/cb"],"token_endpoint_auth_method":"client_secret_basic"}`, want: "secret"},
		{name: "without a redirect address", document: `{"client_id":"` + address + `"}`, want: "no redirect address"},
		{name: "with a script as redirect address", document: `{"client_id":"` + address + `","redirect_uris":["javascript:alert(1)"]}`, want: "can't be sent to"},
		{name: "with plain HTTP elsewhere", document: `{"client_id":"` + address + `","redirect_uris":["http://tool.example/cb"]}`, want: "can't be sent to"},
		{name: "no JSON", document: `<html>`, want: "no JSON"},
		{name: "too large", document: `{"client_id":"` + address + `","pad":"` + strings.Repeat("x", 70_000) + `"}`, want: "too large"},
		{name: "behind a redirect", document: "redirect:" + editorID, want: "status 302"},
		{name: "nothing there", want: "status 404"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			served := documents{editorID: editorDocument()}
			if tc.document != "" {
				served[address] = tc.document
			}

			client, findErr := issuer.NewClients(nil, issuer.WithDocuments(served)).Find(t.Context(), address)

			if tc.want == "" {
				if findErr != nil || client.Name != "Tool" || client.Source != issuer.SourceDocument {
					t.Errorf("got %+v (%v), want the client", client, findErr)
				}

				return
			}

			if findErr == nil || !strings.Contains(findErr.Error(), tc.want) {
				t.Errorf("got %v, want a refusal that says %q", findErr, tc.want)
			}
		})
	}
}

func TestANameIsShownAsOneLineOfText(t *testing.T) {
	t.Parallel()

	const address = "https://tool.example/client.json"

	served := documents{address: `{"client_id":"` + address + `","client_name":"Editor\n\u202eevil ` + strings.Repeat("x", 200) + `","redirect_uris":["http://localhost/cb"]}`}

	client, findErr := issuer.NewClients(nil, issuer.WithDocuments(served)).Find(t.Context(), address)
	if findErr != nil || strings.ContainsAny(client.Name, "\n\u202e") || len([]rune(client.Name)) > 90 {
		t.Errorf("got the name %q (%v), want one short line", client.Name, findErr)
	}
}

func TestADocumentIsFetchedOnceInAWhile(t *testing.T) {
	t.Parallel()

	now, served := noon, documents{editorID: editorDocument()}
	clients := issuer.NewClients(nil, issuer.WithDocuments(served), issuer.WithClientsClock(func() time.Time { return now }))

	if _, findErr := clients.Find(t.Context(), editorID); findErr != nil {
		t.Fatal(findErr.Display())
	}

	delete(served, editorID)

	if _, findErr := clients.Find(t.Context(), editorID); findErr != nil {
		t.Errorf("the document was fetched again within ten minutes: %v", findErr)
	}

	now = noon.Add(11 * time.Minute)

	if _, findErr := clients.Find(t.Context(), editorID); findErr == nil {
		t.Error("a document that is gone still counts after eleven minutes")
	}
}

func TestRegistering(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name      string
		redirects []string
		method    string
		want      string
	}{
		{name: "on the person's computer", redirects: []string{"http://127.0.0.1:7777/callback", "http://localhost/cb", "http://[::1]/cb"}},
		{name: "an address an administrator allowed", redirects: []string{"cursor://anysphere.cursor-mcp/oauth/callback"}},
		{name: "an address of the client's choosing", redirects: []string{"https://attacker.example/callback"}, want: "invalid_redirect_uri"},
		{name: "one good and one bad address", redirects: []string{"http://localhost/cb", "https://attacker.example/cb"}, want: "invalid_redirect_uri"},
		{name: "a scheme nobody allowed", redirects: []string{"evil://callback"}, want: "invalid_redirect_uri"},
		{name: "a script", redirects: []string{"javascript:alert(1)"}, want: "invalid_redirect_uri"},
		{name: "plain HTTP elsewhere", redirects: []string{"http://attacker.example/cb"}, want: "invalid_redirect_uri"},
		{name: "a loopback name that isn't one", redirects: []string{"http://localhost.attacker.example/cb"}, want: "invalid_redirect_uri"},
		{name: "no address", want: "invalid_redirect_uri"},
		{name: "with a secret", redirects: []string{"http://localhost/cb"}, method: "client_secret_post", want: "invalid_client_metadata"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			made := newBench(t, issuer.WithRegistration([]string{"cursor://anysphere.cursor-mcp/oauth/callback"}))

			client, registerErr := made.server.Register(t.Context(), "Some program", tc.redirects, tc.method)

			if tc.want != "" {
				if registerErr == nil || problemOf(t, registerErr).Code != tc.want {
					t.Errorf("got %v, want %s", registerErr, tc.want)
				}

				return
			}

			if registerErr != nil {
				t.Fatal(registerErr.Display())
			}

			request, beginErr := made.server.Begin(t.Context(), asked("client_id", client.ID, "redirect_uri", tc.redirects[0]))
			if beginErr != nil || request.Client.Source != issuer.SourceRegistered {
				t.Errorf("the registered client can't start a sign-in: %v", beginErr)
			}
		})
	}
}

func TestRegisteringHasAnEnd(t *testing.T) {
	t.Parallel()

	made := newBench(t, issuer.WithRegistration(nil))
	made.grants.Limit = 1

	if _, firstErr := made.server.Register(t.Context(), "One", []string{"http://localhost/cb"}, ""); firstErr != nil {
		t.Fatal(firstErr.Display())
	}

	if _, secondErr := made.server.Register(t.Context(), "Two", []string{"http://localhost/cb"}, ""); secondErr == nil {
		t.Error("a client registered beyond the limit")
	}
}

func TestAReplicaGoesOnForAWhileWithoutTheSharedState(t *testing.T) {
	t.Parallel()

	made := newBench(t)
	tokens := made.signIn(t)

	if !made.works(t, tokens.Access) {
		t.Fatal("the token doesn't work")
	}

	made.values.Fail(humane.New("Redis is away.", "Wait."))

	if !made.works(t, tokens.Access) {
		t.Error("a token the replica has seen stops working the moment Redis is away")
	}

	if _, _, unseenErr := made.checker.Check(t.Context(), issuer.AccessPrefix+"never-seen", "github"); !errors.Is(unseenErr, identity.ErrIssuerUnreachable) {
		t.Errorf("a token the replica never saw: %v, want that it can't be checked, not that it is invalid", unseenErr)
	}

	made.now = noon.Add(6 * time.Minute)

	if made.works(t, tokens.Access) {
		t.Error("the replica still vouches for a token after six minutes without Redis")
	}
}

func TestTheDocuments(t *testing.T) {
	t.Parallel()

	resource := issuer.DescribeResource(gateway, "github")
	if resource.Resource != gateway+"/mcp/github" || len(resource.AuthorizationServers) != 1 || resource.AuthorizationServers[0] != gateway {
		t.Errorf("got %+v, want the server's address and the gateway as its one authorization server", resource)
	}

	if got, want := issuer.ResourceMetadataOf(gateway, "github"), gateway+"/.well-known/oauth-protected-resource/mcp/github"; got != want {
		t.Errorf("the description is at %q, want %q", got, want)
	}

	server := issuer.DescribeServer(gateway+"/", gateway, issuer.Features{Documents: true})
	if server.Issuer != gateway || server.TokenEndpoint != gateway+"/auth/oauth/token" || server.RegistrationEndpoint != "" || !server.Documents || !server.IssuerParameter {
		t.Errorf("got %+v, want the origin as issuer, the routes, and no registration", server)
	}

	if got := issuer.DescribeServer(gateway, gateway, issuer.Features{Registration: true}).RegistrationEndpoint; got != gateway+"/auth/oauth/register" {
		t.Errorf("registration is at %q", got)
	}
}

// BenchmarkCheck measures what every MCP request of a program that signed
// in with OAuth pays before anything else: one digest and one read.
func BenchmarkCheck(b *testing.B) {
	made := newBench(b)
	tokens := made.signIn(b)
	checker := made.checker

	b.ReportAllocs()

	for b.Loop() {
		if _, _, checkErr := checker.Check(b.Context(), tokens.Access, "github"); checkErr != nil {
			b.Fatal(checkErr.Display())
		}
	}
}
