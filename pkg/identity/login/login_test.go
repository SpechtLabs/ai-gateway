package login_test

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zalando/go-keyring"

	"github.com/spechtlabs/ai-gateway/pkg/identity/login"
	"github.com/spechtlabs/ai-gateway/pkg/mockprovider"
)

// keychain is an in-memory keychain with the size limit of the strictest
// operating system.
type keychain struct {
	mutex   sync.Mutex
	secrets map[string]string
}

// keychainLimit is what Windows takes for one entry.
const keychainLimit = 2560

func (keychain *keychain) Get(_, user string) (string, error) {
	keychain.mutex.Lock()
	defer keychain.mutex.Unlock()

	secret, found := keychain.secrets[user]
	if !found {
		return "", keyring.ErrNotFound
	}

	return secret, nil
}

func (keychain *keychain) Set(_, user, secret string) error {
	keychain.mutex.Lock()
	defer keychain.mutex.Unlock()

	if len(secret) > keychainLimit {
		return keyring.ErrSetDataTooBig
	}

	if keychain.secrets == nil {
		keychain.secrets = map[string]string{}
	}

	keychain.secrets[user] = secret

	return nil
}

func (keychain *keychain) Delete(_, user string) error {
	keychain.mutex.Lock()
	defer keychain.mutex.Unlock()

	if _, found := keychain.secrets[user]; !found {
		return keyring.ErrNotFound
	}

	delete(keychain.secrets, user)

	return nil
}

// The tokens of a large issuer with many roles are longer than one entry of
// a keychain may be. The session is then spread over several, and a shorter
// one that follows leaves nothing of it behind.
func TestLongSession(t *testing.T) {
	t.Parallel()

	memory := &keychain{}
	store := login.NewStore(t.TempDir(), login.WithKeychain(memory))

	long := &login.Session{Token: strings.Repeat("t", 6000), RefreshToken: strings.Repeat("r", 3000), Gateway: "https://gateway.example.com"}
	if saveErr := store.Save(long); saveErr != nil {
		t.Fatal(saveErr)
	}

	if len(memory.secrets) < 5 {
		t.Errorf("the session is in %d entries, want several", len(memory.secrets))
	}

	if gateway, _, loadErr := store.Addresses(); loadErr != nil || gateway != long.Gateway {
		t.Errorf("gateway = %q, %v", gateway, loadErr)
	}

	if saveErr := store.Save(&login.Session{Token: "short", Gateway: "https://other.example.com"}); saveErr != nil {
		t.Fatal(saveErr)
	}

	if gateway, _, loadErr := store.Addresses(); loadErr != nil || gateway != "https://other.example.com" || len(memory.secrets) != 1 {
		t.Errorf("after a short session: gateway = %q, %v, %d entries", gateway, loadErr, len(memory.secrets))
	}

	if saveErr := store.Save(long); saveErr != nil {
		t.Fatal(saveErr)
	}

	if deleteErr := store.Delete(); deleteErr != nil || len(memory.secrets) != 0 {
		t.Errorf("after delete: %v, %d entries left", deleteErr, len(memory.secrets))
	}
}

// The issuer accepts every refresh token once, like tsidp. Without the lock,
// all but one of the programs that ask at once would lose the session.
func TestSignInAndRefresh(t *testing.T) {
	t.Parallel()

	memory := login.WithKeychain(&keychain{})

	listener := httptest.NewUnstartedServer(nil)
	address := "http://" + listener.Listener.Addr().String()

	server, newErr := mockprovider.New(address)
	if newErr != nil {
		t.Fatal(newErr)
	}

	listener.Config.Handler = server.Handler()
	listener.Start()
	t.Cleanup(listener.Close)

	browser := func(ctx context.Context, target string) error {
		request, requestErr := http.NewRequestWithContext(ctx, http.MethodGet, target, http.NoBody)
		if requestErr != nil {
			return requestErr
		}

		response, getErr := http.DefaultClient.Do(request)
		if getErr != nil {
			return getErr
		}

		return response.Body.Close()
	}

	settings := login.Settings{Issuer: address, ClientID: mockprovider.Audience, Scopes: []string{"openid"}, Token: login.TokenID}

	session, signInErr := login.SignIn(t.Context(), settings, browser, time.Now)
	if signInErr != nil {
		t.Fatal(signInErr.Display())
	}

	directory := t.TempDir()
	if saveErr := login.NewStore(directory, memory).Save(session); saveErr != nil {
		t.Fatal(saveErr.Display())
	}

	current, currentErr := login.NewStore(directory, memory).Fresh(t.Context())
	if currentErr != nil || current != session.Token {
		t.Fatalf("a fresh token was replaced: %v", currentErr)
	}

	// One second before the end, everyone asks at once.
	almost := func() time.Time { return session.Expiry.Add(-time.Second) }

	var group sync.WaitGroup
	for range 10 {
		group.Go(func() {
			if _, freshErr := login.NewStore(directory, memory, login.WithStoreClock(almost)).Fresh(t.Context()); freshErr != nil {
				t.Error(freshErr.Display())
			}
		})
	}

	group.Wait()
}

// jwt returns a token that ends at the given time. Nobody verifies it here.
func jwt(expiry time.Time) string {
	claims := base64.RawURLEncoding.EncodeToString([]byte(`{"exp":` + strconv.FormatInt(expiry.Unix(), 10) + `}`))

	return "e30." + claims + ".c2ln"
}

// OpenID Connect lets an issuer renew a session without a new ID token.
// The session then has nothing to hand out, and says so. A refresh token
// that came with the answer is kept, because the issuer ended the old one.
func TestRefreshWithoutAnIDToken(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

	cases := []struct {
		name      string
		kind      login.TokenKind
		answers   []string
		wantToken string
		wantError string
		wantAsked []string

		// wantScopes is the scope of each request, where it matters.
		wantScopes []string
	}{
		{
			name: "an ID token comes back", kind: login.TokenID,
			answers:   []string{`{"access_token":"a","token_type":"Bearer","refresh_token":"r2","id_token":"` + jwt(now.Add(time.Hour)) + `"}`},
			wantToken: jwt(now.Add(time.Hour)), wantAsked: []string{"r1"},
		},
		{
			// The second request names the scopes of the sign-in, and uses
			// the refresh token the first one returned.
			name: "none comes back until the scopes are named", kind: login.TokenID,
			answers: []string{
				`{"access_token":"` + jwt(now.Add(time.Hour)) + `","token_type":"Bearer","refresh_token":"r2"}`,
				`{"access_token":"a","token_type":"Bearer","refresh_token":"r3","id_token":"` + jwt(now.Add(2*time.Hour)) + `"}`,
			},
			wantToken: jwt(now.Add(2 * time.Hour)), wantAsked: []string{"r1", "r2"}, wantScopes: []string{"", "openid profile"},
		},
		{
			// One retry and no more. What the issuer handed out is kept for
			// the next time someone asks.
			name: "none comes back either way", kind: login.TokenID,
			answers: []string{
				`{"access_token":"` + jwt(now.Add(time.Hour)) + `","token_type":"Bearer","refresh_token":"r2"}`,
				`{"access_token":"` + jwt(now.Add(time.Hour)) + `","token_type":"Bearer","refresh_token":"r3"}`,
				`{"access_token":"a","token_type":"Bearer","refresh_token":"r4","id_token":"` + jwt(now.Add(2*time.Hour)) + `"}`,
			},
			wantError: "without an ID token", wantToken: jwt(now.Add(2 * time.Hour)), wantAsked: []string{"r1", "r2", "r3"},
			wantScopes: []string{"", "openid profile", ""},
		},
		{
			name: "a session with access tokens doesn't need one", kind: login.TokenAccess,
			answers:   []string{`{"access_token":"` + jwt(now.Add(time.Hour)) + `","token_type":"Bearer"}`},
			wantToken: jwt(now.Add(time.Hour)), wantAsked: []string{"r1"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var (
				mutex sync.Mutex
				asked []string
				scope []string
			)

			issuer := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				mutex.Lock()
				defer mutex.Unlock()

				asked = append(asked, request.FormValue("refresh_token"))
				scope = append(scope, request.FormValue("scope"))

				writer.Header().Set("Content-Type", "application/json")
				_, _ = writer.Write([]byte(tc.answers[min(len(asked), len(tc.answers))-1]))
			}))
			t.Cleanup(issuer.Close)

			store := login.NewStore(t.TempDir(), login.WithKeychain(&keychain{}), login.WithStoreClock(func() time.Time { return now }))

			saveErr := store.Save(&login.Session{
				Settings: login.Settings{Issuer: issuer.URL, ClientID: "app", Token: tc.kind, Scopes: []string{"openid", "profile"}},
				TokenURL: issuer.URL, Token: jwt(now.Add(-time.Minute)), Expiry: now.Add(-time.Minute), RefreshToken: "r1",
			})
			if saveErr != nil {
				t.Fatal(saveErr.Display())
			}

			token, freshErr := store.Fresh(t.Context())

			if tc.wantError != "" {
				if freshErr == nil || !strings.Contains(freshErr.Error(), tc.wantError) || len(freshErr.Advice()) == 0 {
					t.Fatalf("Fresh() = %q, %v", token, freshErr)
				}

				// The next attempt uses the refresh token of the failed one.
				token, freshErr = store.Fresh(t.Context())
			}

			if freshErr != nil || token != tc.wantToken {
				t.Fatalf("Fresh() = %q, %v", token, freshErr)
			}

			mutex.Lock()
			defer mutex.Unlock()

			if !slices.Equal(asked, tc.wantAsked) {
				t.Errorf("the issuer was asked with %q, want %q", asked, tc.wantAsked)
			}

			if tc.wantScopes != nil && !slices.Equal(scope, tc.wantScopes) {
				t.Errorf("the scopes were %q, want %q", scope, tc.wantScopes)
			}
		})
	}
}
