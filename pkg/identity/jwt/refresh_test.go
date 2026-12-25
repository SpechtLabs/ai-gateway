package jwt_test

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/identity"
	"github.com/spechtlabs/ai-gateway/pkg/identity/jwt"
)

// rotating is an issuer that can change its keys and be away, with a clock.
type rotating struct {
	address string

	mutex   sync.Mutex
	now     time.Time
	offered jose.JSONWebKeySet
	away    bool
	asked   int
}

func newRotating(t *testing.T) *rotating {
	t.Helper()

	fake := &rotating{now: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}
	mux := http.NewServeMux()
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	fake.address = server.URL

	mux.HandleFunc("GET /.well-known/openid-configuration", func(writer http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(writer).Encode(map[string]any{"issuer": server.URL, "jwks_uri": server.URL + "/keys", "id_token_signing_alg_values_supported": []string{"RS256", "HS256"}})
	})
	// The keys are somewhere else, as they may be.
	mux.Handle("GET /keys", http.RedirectHandler("/moved", http.StatusFound))
	mux.HandleFunc("GET /moved", func(writer http.ResponseWriter, _ *http.Request) {
		fake.mutex.Lock()
		defer fake.mutex.Unlock()

		fake.asked++

		if fake.away {
			writer.WriteHeader(http.StatusTooManyRequests)

			return
		}

		_ = json.NewEncoder(writer).Encode(fake.offered)
	})

	return fake
}

// count returns how often the issuer was asked for its keys.
func (fake *rotating) count() int {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()

	return fake.asked
}

func (fake *rotating) clock() time.Time {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()

	return fake.now
}

// offer replaces the keys the issuer hands out.
func (fake *rotating) offer(keys ...*rsa.PrivateKey) {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()

	fake.offered = jose.JSONWebKeySet{}
	for _, key := range keys {
		fake.offered.Keys = append(fake.offered.Keys, jose.JSONWebKey{Key: key.Public(), KeyID: key.N.String()[:8], Algorithm: "RS256", Use: "sig"})
	}
}

// token signs one that is valid for a day.
func (fake *rotating) token(t *testing.T, key *rsa.PrivateKey) string {
	t.Helper()

	signing, signerErr := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: jose.JSONWebKey{Key: key, KeyID: key.N.String()[:8]}}, nil)
	if signerErr != nil {
		t.Fatal(signerErr)
	}

	now := fake.clock()

	claims, encodeErr := json.Marshal(map[string]any{"iss": fake.address, "aud": "aigw", "sub": "eva", "iat": now.Unix(), "exp": now.Add(24 * time.Hour).Unix()})
	if encodeErr != nil {
		t.Fatal(encodeErr)
	}

	signed, signErr := signing.Sign(claims)
	if signErr != nil {
		t.Fatal(signErr)
	}

	token, serializeErr := signed.CompactSerialize()
	if serializeErr != nil {
		t.Fatal(serializeErr)
	}

	return token
}

// Anybody can send a token with a signature that doesn't fit. The issuer is
// asked for new keys for it, because it could have changed them, but not
// again and again. Once an hour it is asked anyway, so that a key it
// withdrew ends.
func TestHowOftenKeysAreLoaded(t *testing.T) {
	t.Parallel()

	keys := make([]*rsa.PrivateKey, 0, 3)

	for range 3 {
		key, keyErr := rsa.GenerateKey(rand.Reader, 2048)
		if keyErr != nil {
			t.Fatal(keyErr)
		}

		keys = append(keys, key)
	}

	first, second, stranger := keys[0], keys[1], keys[2]

	for _, fixed := range []bool{false, true} {
		name := "keys found by discovery"
		if fixed {
			name = "keys at a fixed address"
		}

		t.Run(name, func(t *testing.T) {
			t.Parallel()

			fake := newRotating(t)
			fake.offer(first)

			settings := config.Issuer{Name: "test", Issuer: fake.address, Audiences: []string{"aigw"}, UserClaim: "sub"}
			if fixed {
				settings.JWKSURL = fake.address + "/keys"
			}

			verifier := jwt.New([]config.Issuer{settings}, jwt.WithClock(fake.clock))
			old, current, forged := fake.token(t, first), fake.token(t, second), fake.token(t, stranger)

			steps := []struct {
				name      string
				after     time.Duration
				change    func()
				token     string
				times     int
				wantAsked int
				wantError string
			}{
				{name: "the first token loads the keys", token: old, times: 20, wantAsked: 1},
				{name: "forged tokens right after it load nothing", token: forged, times: 50, wantAsked: 1, wantError: "could not be verified"},
				{name: "ten seconds later one of them does", after: 10 * time.Second, token: forged, times: 50, wantAsked: 2, wantError: "could not be verified"},
				{name: "a new key works at once when the last look is long ago", after: 11 * time.Second, change: func() { fake.offer(first, second) }, token: current, times: 20, wantAsked: 3},
				{name: "and the old one still does", token: old, times: 5, wantAsked: 3},
				{name: "a withdrawn key goes on for less than an hour", after: 50 * time.Minute, change: func() { fake.offer(second) }, token: old, times: 5, wantAsked: 3},
				{name: "and ends with it", after: 10 * time.Minute, token: old, times: 5, wantAsked: 4, wantError: "could not be verified"},
				{name: "an issuer that is away changes nothing for known keys", after: 2 * time.Hour, change: func() { fake.away = true }, token: current, times: 20, wantAsked: 5},
				{name: "an unknown key can't be checked then", token: forged, times: 20, wantAsked: 5, wantError: "can't be reached"},
				{name: "the hourly look is tried again", after: time.Minute, change: func() { fake.away = false }, token: current, times: 20, wantAsked: 6},
			}

			for _, step := range steps {
				fake.mutex.Lock()
				fake.now = fake.now.Add(step.after)
				fake.mutex.Unlock()

				if step.change != nil {
					step.change()
				}

				for attempt := range step.times {
					_, verifyErr := verifier.Verify(t.Context(), step.token)

					// The library ends a look at the keys in a goroutine,
					// after it gave the result to whoever waited. A call
					// that comes before that goroutine is done gets the
					// same result again, which is right at the same moment
					// and wrong here, where the clock just jumped. So the
					// first call of a step may be made again.
					for wait := 0; attempt == 0 && wait < 200 && (verifyErr != nil) != (step.wantError != ""); wait++ {
						time.Sleep(5 * time.Millisecond)

						_, verifyErr = verifier.Verify(t.Context(), step.token)
					}

					if (verifyErr != nil) != (step.wantError != "") || (verifyErr != nil && !strings.Contains(verifyErr.Error(), step.wantError)) {
						t.Fatalf("%s: error = %v, want %q", step.name, verifyErr, step.wantError)
					}

					if unreachable := errors.Is(verifyErr, identity.ErrIssuerUnreachable); verifyErr != nil && unreachable != strings.Contains(step.wantError, "reached") {
						t.Fatalf("%s: unreachable = %t", step.name, unreachable)
					}
				}

				// The same goroutine of the library can hold up every call
				// of a step where no call waits for anything, so a look
				// that is due may come a moment later. What has to hold
				// at once is that the issuer is not asked too often.
				for wait := 0; fake.count() < step.wantAsked && wait < 400; wait++ {
					time.Sleep(5 * time.Millisecond)

					_, _ = verifier.Verify(t.Context(), step.token)
				}

				if asked := fake.count(); asked != step.wantAsked {
					t.Fatalf("%s: the issuer was asked %d times, want %d", step.name, asked, step.wantAsked)
				}
			}
		})
	}
}
