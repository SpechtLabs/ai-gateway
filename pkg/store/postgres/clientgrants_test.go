package postgres_test

import (
	"crypto/sha256"
	"encoding/base64"
	"net/url"
	"testing"
	"time"

	"github.com/spechtlabs/ai-gateway/pkg/mcp/issuer"
	issuermocks "github.com/spechtlabs/ai-gateway/pkg/mcp/issuer/mocks"
	"github.com/spechtlabs/ai-gateway/pkg/store/postgres/postgrestest"
)

// TestClientGrants runs the sign-in of an MCP client against the tables:
// a grant, its renewal by two processes at once, a refresh token that
// comes back too late, a client that registers itself, and the cleanup.
func TestClientGrants(t *testing.T) {
	const (
		verifier = "a-secret-only-the-client-has-0123456789-0123456789"
		redirect = "http://127.0.0.1:4000/callback"
	)

	database := postgrestest.New(t)
	now := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	values := issuermocks.NewValues(clock)
	server := issuer.New("https://ai.example.com", []string{"wiki"}, issuer.NewClients(nil, issuer.WithRegistered(database)), values, database,
		issuer.WithClock(clock), issuer.WithRegistration(nil))
	checker := issuer.NewChecker(values, clock)
	eva := issuer.Person{ID: "entra:eva", Name: "Eva Example", Issuer: "entra", Groups: []string{"engineering"}}

	client, registerErr := server.Register(t.Context(), "Terminal\x00 tool", []string{"http://127.0.0.1/callback"}, "")
	if registerErr != nil {
		t.Fatalf("Register() = %v", registerErr)
	}

	signIn := func() issuer.Tokens {
		t.Helper()

		sum := sha256.Sum256([]byte(verifier))

		request, beginErr := server.Begin(t.Context(), url.Values{
			"client_id": {client.ID}, "redirect_uri": {redirect}, "response_type": {"code"},
			"code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "code_challenge_method": {"S256"}, "resource": {"https://ai.example.com/mcp/wiki"},
		})
		if beginErr != nil {
			t.Fatalf("Begin() = %v", beginErr)
		}

		back, decideErr := server.Decide(t.Context(), request.ID, eva, eva.Principal(), true)
		if decideErr != nil {
			t.Fatalf("Decide() = %v", decideErr)
		}

		address, _ := url.Parse(back)

		tokens, tokenErr := server.Token(t.Context(), url.Values{
			"grant_type": {"authorization_code"}, "code": {address.Query().Get("code")}, "client_id": {client.ID}, "redirect_uri": {redirect}, "code_verifier": {verifier},
		})
		if tokenErr != nil {
			t.Fatalf("Token() = %v", tokenErr)
		}

		return tokens
	}

	renew := func(refresh string) (issuer.Tokens, bool) {
		tokens, renewErr := server.Token(t.Context(), url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}, "client_id": {client.ID}})
		if renewErr != nil {
			t.Logf("renewing: %s", renewErr.Display())
		}

		return tokens, renewErr == nil
	}

	works := func(access string) bool {
		principal, _, checkErr := checker.Check(t.Context(), access, "wiki")

		return checkErr == nil && principal.ID == eva.ID && principal.InAny([]string{"engineering"})
	}

	first := signIn()
	if !works(first.Access) {
		t.Fatal("the first token doesn't stand for Eva with her groups")
	}

	grants, grantsErr := server.Grants(t.Context(), eva.ID)
	if grantsErr != nil || len(grants) != 1 || grants[0].ClientName != "Terminal tool" || grants[0].Person.Name != "Eva Example" || !grants[0].ExpiresAt.Equal(now.Add(issuer.DefaultKeep)) {
		t.Fatalf("Grants() = %+v, %v", grants, grantsErr)
	}

	// Two processes of one client renew with the same token.
	now = now.Add(50 * time.Minute)

	second, renewed := renew(first.Refresh)
	now = now.Add(20 * time.Second)
	sibling, alsoRenewed := renew(first.Refresh)

	if !renewed || !alsoRenewed || !works(second.Access) || !works(sibling.Access) {
		t.Fatal("two renewals inside the minute did not both get tokens")
	}

	if again, _ := server.Grants(t.Context(), eva.ID); len(again) != 1 || !again[0].UsedAt.Equal(now) {
		t.Fatalf("after the renewals: %+v", again)
	}

	// The same token after the minute ends the grant for everyone.
	now = now.Add(2 * time.Minute)

	if _, late := renew(first.Refresh); late {
		t.Fatal("a refresh token worked a second time after the minute")
	}

	if works(second.Access) || works(sibling.Access) {
		t.Fatal("tokens of the grant work after a refresh token came back")
	}

	if left, _ := server.Grants(t.Context(), eva.ID); len(left) != 0 {
		t.Fatalf("the grant is still there: %+v", left)
	}

	// Signing out with the access token, and ending a grant by its ID.
	tokens := signIn()
	if revokeErr := server.Revoke(t.Context(), tokens.Access); revokeErr != nil || works(tokens.Access) {
		t.Fatalf("Revoke() = %v, the token works: %v", revokeErr, works(tokens.Access))
	}

	tokens = signIn()
	held, _ := server.Grants(t.Context(), eva.ID)

	if _, found, _ := server.End(t.Context(), held[0].ID, "entra:ben", "entra:ben", "test"); found {
		t.Fatal("somebody else ended Eva's grant")
	}

	if _, found, endErr := server.End(t.Context(), held[0].ID, eva.ID, eva.ID, "test"); !found || endErr != nil || works(tokens.Access) {
		t.Fatalf("End() = %v, %v", found, endErr)
	}

	// A grant that is over is deleted, and then the client nobody uses.
	signIn()

	if expireErr := database.ExpireClientGrants(t.Context(), now.Add(issuer.DefaultKeep-time.Hour)); expireErr != nil {
		t.Fatal(expireErr.Display())
	}

	if kept, _ := server.Grants(t.Context(), eva.ID); len(kept) != 1 {
		t.Fatal("a grant was deleted before its time")
	}

	later := now.Add(issuer.DefaultKeep + 31*24*time.Hour)
	if expireErr := database.ExpireClientGrants(t.Context(), later); expireErr != nil {
		t.Fatal(expireErr.Display())
	}

	if _, found, _ := database.RegisteredClient(t.Context(), client.ID); found {
		t.Fatal("a client nobody used for a month is still registered")
	}
}
