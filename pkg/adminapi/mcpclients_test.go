package adminapi

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/identity"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/issuer"
	issuermocks "github.com/spechtlabs/ai-gateway/pkg/mcp/issuer/mocks"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/stop"
	statemocks "github.com/spechtlabs/ai-gateway/pkg/state/mocks"
	storemocks "github.com/spechtlabs/ai-gateway/pkg/store/mocks"
)

const (
	clientVerifier = "a-secret-only-the-client-has-0123456789-0123456789"
	clientRedirect = "http://127.0.0.1:4000/callback"
)

type clientWorld struct {
	*world
	server *issuer.Server
	audit  []v1alpha1.AuditEntry
}

// newClientWorld is a gateway where programs sign in with OAuth, and
// where nobody of the group `viewer` may use the server `wiki`.
func newClientWorld() *clientWorld {
	built := &clientWorld{}
	clock := func() time.Time { return noon }
	clients := issuer.NewClients([]issuer.Client{{ID: "editor", Name: "Editor", Redirects: []string{"http://127.0.0.1/callback"}}})

	built.server = issuer.New("https://ai.example.com", []string{"wiki"}, clients, issuermocks.NewValues(clock), issuermocks.NewGrants(),
		issuer.WithClock(clock),
		issuer.WithAccess(func(principal identity.Principal, _ string) bool { return !principal.InAny([]string{"viewer"}) }),
		issuer.WithRecord(func(_ context.Context, entry v1alpha1.AuditEntry) { built.audit = append(built.audit, entry) }))
	built.world = newWorld(WithClientSignIn(built.server, map[string]string{"wiki": "Wiki"}, 30*24*time.Hour))

	return built
}

// asks starts a sign-in the way a program does and returns its ID.
func (built *clientWorld) asks(t *testing.T) string {
	t.Helper()

	sum := sha256.Sum256([]byte(clientVerifier))

	request, beginErr := built.server.Begin(t.Context(), url.Values{
		"client_id": {"editor"}, "redirect_uri": {clientRedirect}, "response_type": {"code"}, "state": {"s"},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "code_challenge_method": {"S256"}, "resource": {"https://ai.example.com/mcp/wiki"},
	})
	if beginErr != nil {
		t.Fatal(beginErr.Display())
	}

	return request.ID
}

func TestTheConsentPage(t *testing.T) {
	t.Parallel()

	built := newClientWorld()
	id := built.asks(t)

	status, body := send(t, built.handler, "user-1", "GET", "/api/v1/mcp/authorizations/"+id, "", nil)

	var shown v1alpha1.ClientAuthorization

	decodeInto(t, body, &shown)

	want := v1alpha1.ClientAuthorization{ID: id, Client: "Editor", ClientID: "editor", Known: "entered", RedirectTo: "this computer", Server: "wiki", ServerTitle: "Wiki", Allowed: true, Days: 30}
	if status != http.StatusOK || shown != want {
		t.Fatalf("status %d, got\n%+v\nwant\n%+v", status, shown, want)
	}

	// Looking doesn't answer.
	if got, _ := send(t, built.handler, "user-1", "GET", "/api/v1/mcp/authorizations/"+id, "", nil); got != http.StatusOK {
		t.Errorf("a second look got %d", got)
	}

	if got, _ := send(t, built.handler, "", "GET", "/api/v1/mcp/authorizations/"+id, "", nil); got != http.StatusUnauthorized {
		t.Errorf("without a sign-in: %d, want 401", got)
	}

	if got, _ := send(t, built.handler, "user-1", "GET", "/api/v1/mcp/authorizations/nothing", "", nil); got != http.StatusNotFound {
		t.Errorf("a request that doesn't exist: %d, want 404", got)
	}

	status, body = send(t, built.handler, "viewer-1", "GET", "/api/v1/mcp/authorizations/"+id, "", nil)
	decodeInto(t, body, &shown)

	if status != http.StatusOK || shown.Allowed {
		t.Errorf("somebody who may not use the server sees %+v, want that a yes would be refused", shown)
	}

	failed, _ := built.server.Failed(t.Context(), "The gateway doesn't know this client.")

	var refused v1alpha1.ClientAuthorization

	_, body = send(t, built.handler, "user-1", "GET", "/api/v1/mcp/authorizations/"+failed, "", nil)
	decodeInto(t, body, &refused)

	if refused.Problem == "" || refused.Client != "" {
		t.Errorf("a request that can't be answered shows %+v, want only the reason", refused)
	}
}

func TestAnsweringAProgram(t *testing.T) {
	t.Parallel()

	built := newClientWorld()
	target := "/api/v1/mcp/authorizations/" + built.asks(t)

	// Another site can make a browser send this request. It can't add
	// the header.
	forged := func(header http.Header) { header.Set("X-Test-Cookie", "1") }
	if status, _ := send(t, built.handler, "user-1", "POST", target, `{"allow":true}`, forged); status != http.StatusForbidden {
		t.Fatalf("a yes another site sent: %d, want 403", status)
	}

	if status, _ := send(t, built.handler, "viewer-1", "POST", target, `{"allow":true}`, csrf); status != http.StatusForbidden {
		t.Fatalf("a yes for a server the person may not use: %d, want 403", status)
	}

	target = "/api/v1/mcp/authorizations/" + built.asks(t)

	status, body := send(t, built.handler, "user-1", "POST", target, `{"allow":true}`, csrf)

	var answer v1alpha1.ClientRedirect

	decodeInto(t, body, &answer)

	back, _ := url.Parse(answer.Redirect)
	if status != http.StatusOK || !strings.HasPrefix(answer.Redirect, clientRedirect) || back.Query().Get("code") == "" || back.Query().Get("state") != "s" {
		t.Fatalf("status %d, the browser goes to %q, want the program's address with a code and its state", status, answer.Redirect)
	}

	if got, _ := send(t, built.handler, "user-1", "POST", target, `{"allow":true}`, csrf); got != http.StatusNotFound {
		t.Errorf("a second answer: %d, want 404", got)
	}

	tokens, tokenErr := built.server.Token(t.Context(), url.Values{
		"grant_type": {"authorization_code"}, "code": {back.Query().Get("code")}, "client_id": {"editor"}, "redirect_uri": {clientRedirect}, "code_verifier": {clientVerifier},
	})
	if tokenErr != nil || tokens.Access == "" {
		t.Fatalf("the code gives no tokens: %v", tokenErr)
	}

	if len(built.audit) != 1 || built.audit[0].Action != issuer.ActionAllow || built.audit[0].Actor != "entra:user-1" {
		t.Errorf("the audit log has %+v, want the yes of user-1", built.audit)
	}

	status, body = send(t, built.handler, "user-1", "POST", "/api/v1/mcp/authorizations/"+built.asks(t), `{"allow":false}`, csrf)
	decodeInto(t, body, &answer)

	if status != http.StatusOK || !strings.Contains(answer.Redirect, "error=access_denied") {
		t.Errorf("a no: status %d and %q, want the program told access_denied", status, answer.Redirect)
	}
}

func TestTheProgramsAPersonAllowed(t *testing.T) {
	t.Parallel()

	built := newClientWorld()

	allow := func(user string) {
		t.Helper()

		status, body := send(t, built.handler, user, "POST", "/api/v1/mcp/authorizations/"+built.asks(t), `{"allow":true}`, csrf)

		var answer v1alpha1.ClientRedirect

		decodeInto(t, body, &answer)

		back, _ := url.Parse(answer.Redirect)

		_, tokenErr := built.server.Token(t.Context(), url.Values{
			"grant_type": {"authorization_code"}, "code": {back.Query().Get("code")}, "client_id": {"editor"}, "redirect_uri": {clientRedirect}, "code_verifier": {clientVerifier},
		})
		if status != http.StatusOK || tokenErr != nil {
			t.Fatalf("status %d, %v", status, tokenErr)
		}
	}

	list := func(as, query string) (int, v1alpha1.ClientGrantList) {
		t.Helper()

		status, body := send(t, built.handler, as, "GET", "/api/v1/mcp/clients"+query, "", nil)

		var grants v1alpha1.ClientGrantList
		if status == http.StatusOK {
			decodeInto(t, body, &grants)
		}

		return status, grants
	}

	allow("user-1")
	allow("user-2")

	status, own := list("user-1", "")
	if status != http.StatusOK || !own.Enabled || len(own.Items) != 1 || own.Items[0].Client != "Editor" || own.Items[0].ServerTitle != "Wiki" || !own.Items[0].ExpiresAt.Equal(noon.Add(30*24*time.Hour)) {
		t.Fatalf("status %d, user-1 sees %+v, want their one program", status, own)
	}

	if status, _ := list("user-1", "?user=entra:user-2"); status != http.StatusForbidden {
		t.Errorf("user-1 asks for user-2's programs: %d, want 403", status)
	}

	_, others := list("viewer-1", "?user=entra:user-2")
	if len(others.Items) != 1 || others.Items[0].User != "entra:user-2" {
		t.Fatalf("a viewer sees %+v of user-2, want one program", others)
	}

	theirs := "/api/v1/mcp/clients/" + others.Items[0].ID

	if status, _ := send(t, built.handler, "user-1", "DELETE", theirs, "", csrf); status != http.StatusNotFound {
		t.Errorf("user-1 removes user-2's program: %d, want 404", status)
	}

	if status, _ := send(t, built.handler, "viewer-1", "DELETE", theirs, "", csrf); status != http.StatusNotFound {
		t.Errorf("a viewer removes user-2's program: %d, want 404", status)
	}

	if status, _ := send(t, built.handler, "admin-1", "DELETE", theirs, "", csrf); status != http.StatusOK {
		t.Errorf("an admin removes user-2's program: %d, want 200", status)
	}

	if last := built.audit[len(built.audit)-1]; last.Action != issuer.ActionRevoke || last.Actor != "entra:admin-1" || last.Target != "entra:user-2" {
		t.Errorf("the audit log ends with %+v, want that admin-1 removed a program of user-2", last)
	}

	if status, _ := send(t, built.handler, "user-1", "DELETE", "/api/v1/mcp/clients/"+own.Items[0].ID, "", csrf); status != http.StatusOK {
		t.Errorf("user-1 removes their own program: %d, want 200", status)
	}

	if _, left := list("user-1", ""); len(left.Items) != 0 {
		t.Errorf("user-1 still has %+v", left.Items)
	}
}

func TestWithoutTheSignInTheListIsEmpty(t *testing.T) {
	t.Parallel()

	built := newWorld()

	status, body := send(t, built.handler, "user-1", "GET", "/api/v1/mcp/clients", "", nil)

	var grants v1alpha1.ClientGrantList

	decodeInto(t, body, &grants)

	if status != http.StatusOK || grants.Enabled || grants.Items == nil {
		t.Errorf("status %d, got %s, want an empty list that says the sign-in is off", status, body)
	}

	if status, _ := send(t, built.handler, "user-1", "GET", "/api/v1/mcp/authorizations/x", "", nil); status != http.StatusNotFound {
		t.Errorf("a request where the sign-in is off: %d, want 404", status)
	}
}

// Cutting a person off ends what they allowed programs to do, because a
// program renews its tokens by itself and would outlive the cut.
func TestDisconnectingAPersonEndsTheirPrograms(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name, body   string
		wantLeft     int
		wantPrograms string
	}{
		{name: "from everything", body: `{"user":"entra:user-1"}`, wantPrograms: "Editor at wiki"},
		{name: "from the server of the program", body: `{"user":"entra:user-1","server":"wiki"}`, wantPrograms: "Editor at wiki"},
		{name: "from another server", body: `{"user":"entra:user-1","server":"tracker"}`, wantLeft: 1},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			clock := func() time.Time { return noon }
			stops := &storemocks.Stops{}
			lever := stop.NewSwitch(stops, &statemocks.Jobs{}, clock)
			control := stop.NewControl(lever, &heldTokens{held: map[string][]string{}}, []stop.Server{{Key: "tracker"}, {Key: "wiki", Personal: true}})

			var audit []v1alpha1.AuditEntry

			server := issuer.New("https://ai.example.com", []string{"wiki"}, issuer.NewClients([]issuer.Client{{ID: "editor", Name: "Editor", Redirects: []string{"http://127.0.0.1/callback"}}}),
				issuermocks.NewValues(clock), issuermocks.NewGrants(), issuer.WithClock(clock),
				issuer.WithRecord(func(_ context.Context, entry v1alpha1.AuditEntry) { audit = append(audit, entry) }))
			built := &clientWorld{server: server, world: newWorld(WithToolControl(control), WithClientSignIn(server, map[string]string{"wiki": "Wiki"}, 30*24*time.Hour))}

			var tokens [2]issuer.Tokens

			for index, user := range []string{"user-1", "user-2"} {
				_, body := send(t, built.handler, user, "POST", "/api/v1/mcp/authorizations/"+built.asks(t), `{"allow":true}`, csrf)

				var answer v1alpha1.ClientRedirect

				decodeInto(t, body, &answer)

				back, _ := url.Parse(answer.Redirect)

				issued, tokenErr := server.Token(t.Context(), url.Values{
					"grant_type": {"authorization_code"}, "code": {back.Query().Get("code")}, "client_id": {"editor"}, "redirect_uri": {clientRedirect}, "code_verifier": {clientVerifier},
				})
				if tokenErr != nil {
					t.Fatal(tokenErr.Display())
				}

				tokens[index] = issued
			}

			if status, body := send(t, built.handler, "admin-1", "POST", "/api/v1/mcp/disconnections", tc.body, csrf); status != http.StatusOK {
				t.Fatalf("status %d: %s", status, body)
			}

			left, _ := server.Grants(t.Context(), "entra:user-1")
			others, _ := server.Grants(t.Context(), "entra:user-2")

			if len(left) != tc.wantLeft || len(others) != 1 {
				t.Fatalf("user-1 has %d programs, want %d, and user-2 has %d, want 1", len(left), tc.wantLeft, len(others))
			}

			// The program can't renew what it has.
			_, renewErr := server.Token(t.Context(), url.Values{"grant_type": {"refresh_token"}, "refresh_token": {tokens[0].Refresh}, "client_id": {"editor"}})
			if ended := renewErr != nil; ended != (tc.wantLeft == 0) {
				t.Errorf("renewing the token of user-1's program: %v", renewErr)
			}

			if _, renewErr := server.Token(t.Context(), url.Values{"grant_type": {"refresh_token"}, "refresh_token": {tokens[1].Refresh}, "client_id": {"editor"}}); renewErr != nil {
				t.Errorf("renewing the token of user-2's program: %s", renewErr.Display())
			}

			entries := stops.Recorded()
			if len(entries) != 1 || entries[0].Details["programs"] != tc.wantPrograms {
				t.Fatalf("audit log: %+v", entries)
			}

			if tc.wantLeft == 0 {
				if last := audit[len(audit)-1]; last.Action != issuer.ActionRevoke || last.Actor != "entra:admin-1" || last.Target != "entra:user-1" {
					t.Errorf("the audit log ends with %+v", last)
				}
			}
		})
	}
}
