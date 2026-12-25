package signer_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/mcp/signer"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/upstream"
	"github.com/spechtlabs/ai-gateway/pkg/state/mocks"
)

const (
	gateway = "https://ai.example.com"
	eva     = "corp:eva"
)

// clock is a clock a test moves.
type clock struct {
	mutex sync.Mutex
	now   time.Time
}

func (clock *clock) Now() time.Time {
	clock.mutex.Lock()
	defer clock.mutex.Unlock()

	return clock.now
}

func (clock *clock) Add(by time.Duration) {
	clock.mutex.Lock()
	defer clock.mutex.Unlock()

	clock.now = clock.now.Add(by)
}

func newClock() *clock {
	return &clock{now: time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)}
}

func servers() map[string]signer.Server {
	return map[string]signer.Server{
		"wiki": {Audience: "https://wiki.example.com/mcp"},
		"hr":   {Audience: "urn:hr", Groups: true},
	}
}

// started is a signer that has its key.
func started(t *testing.T, keyring *mocks.Keyring, now *clock) *signer.Signer {
	t.Helper()

	built := signer.New(gateway, keyring, servers(), signer.WithClock(now.Now))
	if startErr := built.MakeKey(t.Context()); startErr != nil {
		t.Fatal(startErr.Display())
	}

	return built
}

// keys reads the key set a signer serves.
func keys(t *testing.T, from *signer.Signer) jose.JSONWebKeySet {
	t.Helper()

	recorder := httptest.NewRecorder()
	from.ServeHTTP(recorder, httptest.NewRequestWithContext(t.Context(), http.MethodGet, signer.Path, nil))

	var set jose.JSONWebKeySet
	if decodeErr := json.Unmarshal(recorder.Body.Bytes(), &set); decodeErr != nil || recorder.Code != http.StatusOK {
		t.Fatalf("the key set is %d %s: %v", recorder.Code, recorder.Body, decodeErr)
	}

	if kind := recorder.Header().Get("Content-Type"); kind != "application/jwk-set+json" {
		t.Errorf("the key set is served as %q", kind)
	}

	return set
}

// verified checks a token against a key set, as a server does, and
// returns what it says.
func verified(t *testing.T, token string, set jose.JSONWebKeySet) (map[string]any, bool) {
	t.Helper()

	parsed, parseErr := jose.ParseSignedCompact(token, []jose.SignatureAlgorithm{jose.ES256})
	if parseErr != nil {
		t.Fatalf("the token doesn't parse: %v", parseErr)
	}

	found := set.Key(parsed.Signatures[0].Header.KeyID)
	if len(found) != 1 {
		return nil, false
	}

	payload, verifyErr := parsed.Verify(found[0])
	if verifyErr != nil {
		return nil, false
	}

	var said map[string]any
	if decodeErr := json.Unmarshal(payload, &said); decodeErr != nil {
		t.Fatal(decodeErr)
	}

	return said, true
}

func TestATokenNamesThePerson(t *testing.T) {
	t.Parallel()

	now := newClock()
	built := started(t, &mocks.Keyring{}, now)
	ctx := upstream.WithPerson(t.Context(), upstream.Person{Name: "eva@example.com", Groups: []string{"engineering", "oncall"}, Token: "never-in-a-token"})

	cases := []struct {
		name       string
		server     string
		wantAud    string
		wantGroups bool
	}{
		{name: "for the server's address", server: "wiki", wantAud: "https://wiki.example.com/mcp"},
		{name: "with the groups where they are asked for", server: "hr", wantAud: "urn:hr", wantGroups: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			token, tokenErr := built.Token(ctx, eva, tc.server)
			if tokenErr != nil {
				t.Fatal(tokenErr.Display())
			}

			said, valid := verified(t, token, keys(t, built))
			if !valid {
				t.Fatal("the token doesn't verify against the gateway's keys")
			}

			at := float64(now.Now().Unix())
			if said["iss"] != gateway || said["sub"] != eva || said["aud"] != tc.wantAud || said["name"] != "eva@example.com" ||
				said["exp"] != at+300 || said["iat"] != at || said["nbf"] != at-60 || len(said["jti"].(string)) != 32 {
				t.Errorf("the token says %v", said)
			}

			if _, hasGroups := said["groups"]; hasGroups != tc.wantGroups {
				t.Errorf("groups in the token: %t, want %t", hasGroups, tc.wantGroups)
			}

			if strings.Contains(token, "never-in-a-token") || len(said) > 9 {
				t.Errorf("the token says more than it should: %v", said)
			}
		})
	}
}

func TestTwoTokensDiffer(t *testing.T) {
	t.Parallel()

	built := started(t, &mocks.Keyring{}, newClock())

	first, _ := built.Token(t.Context(), eva, "wiki")
	second, _ := built.Token(t.Context(), eva, "wiki")

	if first == "" || first == second {
		t.Error("two calls got the same token")
	}
}

func TestWhoGetsNoToken(t *testing.T) {
	t.Parallel()

	built := started(t, &mocks.Keyring{}, newClock())

	cases := []struct {
		name   string
		signer *signer.Signer
		user   string
		server string
		want   string
	}{
		{name: "nobody", signer: built, server: "wiki", want: "has to name a person"},
		{name: "a server that isn't signed for", signer: built, user: eva, server: "github", want: "signs no tokens for the MCP server github"},
		{name: "before the key is made", signer: signer.New(gateway, &mocks.Keyring{}, servers()), user: eva, server: "wiki", want: "no key to sign with yet"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			token, tokenErr := tc.signer.Token(t.Context(), tc.user, tc.server)
			if tokenErr == nil || token != "" || !strings.Contains(tokenErr.Error(), tc.want) {
				t.Errorf("Token() = %q, %v, want %q", token, tokenErr, tc.want)
			}
		})
	}

	// A refused token is not followed by another: the advice says what
	// the server has to check.
	_, renewErr := built.Renew(t.Context(), eva, "wiki", "refused")
	if renewErr == nil || !strings.Contains(strings.Join(renewErr.Advice(), " "), gateway+signer.Path) {
		t.Errorf("Renew() = %v", renewErr)
	}
}

// Any replica hands out the keys of all of them, and goes on doing so
// while Redis is away.
func TestReplicasShareTheirKeys(t *testing.T) {
	t.Parallel()

	now, keyring := newClock(), &mocks.Keyring{}
	first, second := started(t, keyring, now), started(t, keyring, now)

	token, _ := first.Token(t.Context(), eva, "wiki")

	if _, valid := verified(t, token, keys(t, second)); !valid {
		t.Fatal("the other replica doesn't hand out the key the token was signed with")
	}

	keyring.Failure = humane.New("Redis is away.", "Wait.")

	now.Add(time.Minute)

	if _, valid := verified(t, token, keys(t, second)); !valid {
		t.Error("without Redis the other replica forgot the key")
	}

	// Its own key needs no Redis at all.
	alone := signer.New(gateway, keyring, servers(), signer.WithClock(now.Now))
	if startErr := alone.MakeKey(t.Context()); startErr != nil {
		t.Fatal(startErr.Display())
	}

	own, _ := alone.Token(t.Context(), eva, "wiki")
	if _, valid := verified(t, own, keys(t, alone)); !valid {
		t.Error("a replica without Redis doesn't hand out its own key")
	}
}

// A key lasts a day. The one before is handed out as long as a token it
// signed can be valid, and no longer.
func TestAKeyIsReplaced(t *testing.T) {
	t.Parallel()

	now, keyring := newClock(), &mocks.Keyring{}
	built := started(t, keyring, now)

	old, _ := built.Token(t.Context(), eva, "wiki")
	before := keys(t, built).Keys[0].KeyID

	now.Add(23 * time.Hour)

	if publishErr := built.Publish(t.Context()); publishErr != nil || keys(t, built).Keys[0].KeyID != before || len(keys(t, built).Keys) != 1 {
		t.Fatalf("after 23 hours the key changed: %v", publishErr)
	}

	now.Add(time.Hour)

	if publishErr := built.Publish(t.Context()); publishErr != nil {
		t.Fatal(publishErr.Display())
	}

	fresh, _ := built.Token(t.Context(), eva, "wiki")
	set := keys(t, built)

	if _, valid := verified(t, fresh, set); !valid || len(set.Keys) != 2 {
		t.Fatalf("after a day there are %d keys, want the new one and the one before", len(set.Keys))
	}

	if _, valid := verified(t, old, set); !valid {
		t.Error("a token of the key before no longer verifies right after the change")
	}

	if kept := keyring.Kept(before); kept < 2*signer.Lifetime {
		t.Errorf("a key is published for %s, shorter than two tokens last", kept)
	}

	// Once no token of the old key can be valid, it is gone: here, and
	// with the others once it expires there.
	now.Add(2 * signer.Lifetime)
	keyring.Drop(before)

	if publishErr := built.Publish(t.Context()); publishErr != nil {
		t.Fatal(publishErr.Display())
	}

	if set = keys(t, built); len(set.Keys) != 1 || set.Keys[0].KeyID == before {
		t.Errorf("the old key is still handed out: %d keys", len(set.Keys))
	}
}

func BenchmarkToken(b *testing.B) {
	built := signer.New(gateway, &mocks.Keyring{}, servers())
	if startErr := built.MakeKey(b.Context()); startErr != nil {
		b.Fatal(startErr.Display())
	}

	ctx := upstream.WithPerson(b.Context(), upstream.Person{Name: "eva@example.com", Groups: []string{"engineering", "oncall"}})

	b.ReportAllocs()

	for b.Loop() {
		if _, tokenErr := built.Token(ctx, eva, "hr"); tokenErr != nil {
			b.Fatal(tokenErr.Display())
		}
	}
}
