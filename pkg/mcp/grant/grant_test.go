package grant_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/envelope/keyring"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/grant"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/oauth"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/vault"
	"github.com/spechtlabs/ai-gateway/pkg/state"
	"github.com/spechtlabs/ai-gateway/pkg/state/mocks"
)

const (
	eva    = "mock:eva"
	github = "github"
)

// issuer is an authorization server that replaces the refresh token with
// every use and ends the sign-in when an old one comes back, as the strict
// ones do.
type issuer struct {
	mutex    sync.Mutex
	clock    func() time.Time
	current  string
	count    int
	revoked  []string
	gone     bool
	asked    []string
	down     bool
	lifetime time.Duration
	slow     chan struct{}
}

func (server *issuer) Refresh(_ context.Context, registration vault.Registration, refresh string) (oauth.Grant, humane.Error) {
	if server.slow != nil {
		<-server.slow
	}

	server.mutex.Lock()
	defer server.mutex.Unlock()

	server.asked = append(server.asked, registration.ClientID+":"+registration.ClientSecret)

	if server.down {
		return oauth.Grant{}, humane.New("The authorization server is down.", "Try again.")
	}

	if server.gone || refresh != server.current {
		server.gone = true

		return oauth.Grant{}, &oauth.InvalidGrantError{}
	}

	server.count++
	server.current = fmt.Sprintf("refresh-%d", server.count)

	return oauth.Grant{Access: fmt.Sprintf("access-%d", server.count), Refresh: server.current, ExpiresAt: server.clock().Add(server.lifetime)}, nil
}

func (server *issuer) Revoke(_ context.Context, _ vault.Registration, token string) (bool, humane.Error) {
	server.mutex.Lock()
	defer server.mutex.Unlock()

	server.revoked = append(server.revoked, token)

	return true, nil
}

type fixture struct {
	entries *mocks.Vault
	sealer  *vault.Sealer
	issuer  *issuer
	now     time.Time
	mutex   sync.Mutex
}

func (setup *fixture) clock() time.Time {
	setup.mutex.Lock()
	defer setup.mutex.Unlock()

	return setup.now
}

func (setup *fixture) advance(by time.Duration) {
	setup.mutex.Lock()
	defer setup.mutex.Unlock()

	setup.now = setup.now.Add(by)
}

// keeper returns one replica's keeper. Several share the vault.
func (setup *fixture) keeper() *grant.Keeper {
	return grant.New(setup.entries, setup.sealer, map[string]grant.Refresher{github: setup.issuer},
		grant.WithClock(setup.clock), grant.WithSleep(func(context.Context, time.Duration) { time.Sleep(time.Millisecond) }))
}

func newFixture(t *testing.T) *fixture {
	t.Helper()

	setup := &fixture{
		entries: &mocks.Vault{}, now: time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC),
		sealer: vault.New(keyring.New("k1", []keyring.Key{{ID: "k1", Secret: bytes.Repeat([]byte{7}, keyring.KeySize)}})),
	}
	setup.issuer = &issuer{clock: setup.clock, current: "refresh-0", lifetime: time.Hour}

	client, sealErr := setup.sealer.Seal(state.Vaulted{Kind: state.KindClient, Server: github, Issuer: "https://issuer.example"},
		vault.Registration{ClientID: "gateway", TokenEndpoint: "https://issuer.example/token"})
	if sealErr != nil {
		t.Fatalf("Seal() = %v", sealErr)
	}

	if _, writeErr := setup.entries.Vault(t.Context(), client, 0); writeErr != nil {
		t.Fatalf("Vault() = %v", writeErr)
	}

	saveErr := setup.keeper().Save(t.Context(), eva, github, "https://issuer.example",
		oauth.Grant{Access: "access-0", Refresh: "refresh-0", ExpiresAt: setup.now.Add(time.Hour)}, []string{"repo"})
	if saveErr != nil {
		t.Fatalf("Save() = %v", saveErr)
	}

	return setup
}

func TestTokenIsHandedOutWhileItLasts(t *testing.T) {
	setup := newFixture(t)
	keeper := setup.keeper()

	token, tokenErr := keeper.Token(t.Context(), eva, github)
	if tokenErr != nil || token != "access-0" || setup.issuer.count != 0 {
		t.Fatalf("Token() = %q, %v after %d refreshes, want the stored token", token, tokenErr, setup.issuer.count)
	}

	var needed *grant.NeededError
	if _, otherErr := keeper.Token(t.Context(), "mock:ben", github); !errors.As(otherErr, &needed) || needed.Lost {
		t.Fatalf("Token() for somebody who never connected = %v, want a NeededError", otherErr)
	}

	connections, listErr := keeper.Connections(t.Context(), eva)
	if listErr != nil || len(connections) != 1 || connections[0].Server != github || connections[0].Scopes[0] != "repo" || connections[0].Lost {
		t.Fatalf("Connections() = %+v, %v", connections, listErr)
	}
}

// TestManyReplicasRefreshOnce is the failure most gateways have: several
// replicas see the token end at the same moment. The authorization server
// here ends the sign-in at the first refresh token it sees twice.
func TestManyReplicasRefreshOnce(t *testing.T) {
	setup := newFixture(t)
	setup.advance(59*time.Minute + 30*time.Second)

	setup.issuer.slow = make(chan struct{})

	const callers = 24

	tokens, problems := make([]string, callers), make([]humane.Error, callers)

	var waiting sync.WaitGroup

	for caller := range callers {
		waiting.Go(func() {
			tokens[caller], problems[caller] = setup.keeper().Token(context.Background(), eva, github)
		})
	}

	// Everybody is waiting by now, for the lock or for the server.
	time.Sleep(20 * time.Millisecond)
	close(setup.issuer.slow)
	waiting.Wait()

	for caller := range callers {
		if problems[caller] != nil || tokens[caller] != "access-1" {
			t.Fatalf("caller %d got %q, %v, want access-1", caller, tokens[caller], problems[caller])
		}
	}

	if setup.issuer.count != 1 || setup.issuer.gone {
		t.Fatalf("the authorization server saw %d refreshes and gone=%v, want one refresh and a living sign-in", setup.issuer.count, setup.issuer.gone)
	}
}

func TestRefreshOutcomes(t *testing.T) {
	cases := []struct {
		name    string
		prepare func(setup *fixture)
		token   string
		lost    bool
		fails   bool
	}{
		{name: "renews shortly before the end", prepare: func(setup *fixture) { setup.advance(59*time.Minute + 30*time.Second) }, token: "access-1"},
		{name: "renews after the end", prepare: func(setup *fixture) { setup.advance(2 * time.Hour) }, token: "access-1"},
		{
			name: "keeps the token while the server is down", token: "access-0",
			prepare: func(setup *fixture) { setup.advance(59*time.Minute + 30*time.Second); setup.issuer.down = true },
		},
		{
			name: "fails without losing the sign-in when the server is down and the token has ended", fails: true,
			prepare: func(setup *fixture) { setup.advance(2 * time.Hour); setup.issuer.down = true },
		},
		{
			name: "is lost when the server takes the sign-in away", lost: true,
			prepare: func(setup *fixture) { setup.advance(2 * time.Hour); setup.issuer.gone = true },
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setup := newFixture(t)
			tc.prepare(setup)

			token, tokenErr := setup.keeper().Token(t.Context(), eva, github)

			var needed *grant.NeededError

			switch {
			case tc.lost:
				if !errors.As(tokenErr, &needed) || !needed.Lost {
					t.Fatalf("Token() = %q, %v, want a lost sign-in", token, tokenErr)
				}
			case tc.fails:
				if tokenErr == nil || errors.As(tokenErr, &needed) {
					t.Fatalf("Token() = %q, %v, want a failure that is no lost sign-in", token, tokenErr)
				}
			case tokenErr != nil || token != tc.token:
				t.Fatalf("Token() = %q, %v, want %q", token, tokenErr, tc.token)
			}

			connections, _ := setup.keeper().Connections(t.Context(), eva)
			if len(connections) != 1 || connections[0].Lost != tc.lost {
				t.Fatalf("Connections() = %+v, want lost=%v", connections, tc.lost)
			}
		})
	}
}

// TestLostTokensAreForgotten checks that a sign-in the server took away
// leaves no token behind.
func TestLostTokensAreForgotten(t *testing.T) {
	setup := newFixture(t)
	setup.advance(2 * time.Hour)
	setup.issuer.gone = true

	_, _ = setup.keeper().Token(t.Context(), eva, github)

	entry, _, _ := setup.entries.Vaulted(t.Context(), state.KindGrant, eva, github)

	var tokens vault.Tokens
	if openErr := setup.sealer.Open(entry, &tokens); openErr != nil || tokens != (vault.Tokens{}) {
		t.Fatalf("the lost entry holds %+v, %v, want no tokens", tokens, openErr)
	}

	// Connecting again makes it usable.
	_ = setup.keeper().Save(t.Context(), eva, github, "https://issuer.example", oauth.Grant{Access: "new"}, nil)

	if token, tokenErr := setup.keeper().Token(t.Context(), eva, github); tokenErr != nil || token != "new" {
		t.Fatalf("Token() after connecting again = %q, %v", token, tokenErr)
	}
}

func TestRenewAfterTheServerRefused(t *testing.T) {
	setup := newFixture(t)
	keeper := setup.keeper()

	// The stored token looks good for an hour, and the server refuses it.
	token, renewErr := keeper.Renew(t.Context(), eva, github, "access-0")
	if renewErr != nil || token != "access-1" {
		t.Fatalf("Renew() = %q, %v, want a new token", token, renewErr)
	}

	// A second request that was refused with the old token gets the new
	// one without another refresh.
	token, renewErr = keeper.Renew(t.Context(), eva, github, "access-0")
	if renewErr != nil || token != "access-1" || setup.issuer.count != 1 {
		t.Fatalf("Renew() of an old token = %q, %v after %d refreshes", token, renewErr, setup.issuer.count)
	}
}

// TestAClientThatWasCorrected: the vault holds the client of the first
// sign-in. One an administrator enters later is used for the sign-ins
// people already have.
func TestAClientThatWasCorrected(t *testing.T) {
	setup := newFixture(t)

	secret := func(context.Context) (string, humane.Error) { return "s3", nil }
	keeper := grant.New(setup.entries, setup.sealer, map[string]grant.Refresher{github: setup.issuer},
		grant.WithClock(setup.clock), grant.WithClients(map[string]grant.Client{github: {ID: "corrected", Secret: secret}}))

	if _, renewErr := keeper.Renew(t.Context(), eva, github, "access-0"); renewErr != nil {
		t.Fatalf("Renew() = %v", renewErr)
	}

	if len(setup.issuer.asked) != 1 || setup.issuer.asked[0] != "corrected:s3" {
		t.Fatalf("the authorization server was asked as %v, want the corrected client", setup.issuer.asked)
	}
}

func TestDisconnect(t *testing.T) {
	setup := newFixture(t)
	keeper := setup.keeper()

	revoked, disconnectErr := keeper.Disconnect(t.Context(), eva, github)
	if disconnectErr != nil || !revoked || len(setup.issuer.revoked) != 1 || setup.issuer.revoked[0] != "refresh-0" {
		t.Fatalf("Disconnect() = %v, %v, revoked %v, want the refresh token revoked", revoked, disconnectErr, setup.issuer.revoked)
	}

	var needed *grant.NeededError
	if _, tokenErr := keeper.Token(t.Context(), eva, github); !errors.As(tokenErr, &needed) || needed.Lost {
		t.Fatalf("Token() after Disconnect = %v, want a NeededError", tokenErr)
	}

	if again, againErr := keeper.Disconnect(t.Context(), eva, github); again || againErr != nil {
		t.Fatalf("Disconnect() of nothing = %v, %v", again, againErr)
	}

	// The removal reaches the workers, so that a restore doesn't bring
	// the sign-in back.
	waiting, _ := setup.entries.WaitingVaulted(t.Context(), 100)
	if last := waiting[len(waiting)-1].Vaulted; !last.Deleted || last.User != eva {
		t.Fatalf("the last change is %+v, want the removal", last)
	}
}

// Whoever listens hears when a person's tools of a server become others:
// when a sign-in is stored, lost or removed, and at no other time.
func TestASignInThatChangesIsTold(t *testing.T) {
	setup := newFixture(t)

	var (
		mutex sync.Mutex
		told  []string
	)

	keeper := grant.New(setup.entries, setup.sealer, map[string]grant.Refresher{github: setup.issuer}, grant.WithClock(setup.clock),
		grant.WithSleep(func(context.Context, time.Duration) { time.Sleep(time.Millisecond) }),
		grant.WithChanged(func(_ context.Context, user, server string) {
			mutex.Lock()
			defer mutex.Unlock()

			told = append(told, user+" at "+server)
		}))

	heard := func() int {
		mutex.Lock()
		defer mutex.Unlock()

		return len(told)
	}

	steps := []struct {
		name string
		do   func()
		want int
	}{
		{name: "a token that is handed out", do: func() { _, _ = keeper.Token(t.Context(), eva, github) }, want: 0},
		{name: "a refresh", do: func() {
			setup.advance(2 * time.Hour)

			_, _ = keeper.Token(t.Context(), eva, github)
		}, want: 0},
		{name: "a sign-in the server no longer accepts", do: func() {
			setup.advance(2 * time.Hour)
			setup.issuer.gone = true

			_, _ = keeper.Token(t.Context(), eva, github)
		}, want: 1},
		{name: "connecting again", do: func() {
			_ = keeper.Save(t.Context(), eva, github, "https://issuer.example", oauth.Grant{Access: "new", Refresh: "r"}, nil)
		}, want: 2},
		{name: "disconnecting", do: func() { _, _ = keeper.Disconnect(t.Context(), eva, github) }, want: 3},
		{name: "disconnecting what is gone", do: func() { _, _ = keeper.Disconnect(t.Context(), eva, github) }, want: 3},
	}

	for _, step := range steps {
		step.do()

		if got := heard(); got != step.want {
			t.Fatalf("after %s: told %d times (%v), want %d", step.name, got, told, step.want)
		}
	}

	if told[0] != eva+" at "+github {
		t.Errorf("told %q", told[0])
	}
}
