package login_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/zalando/go-keyring"

	"github.com/spechtlabs/ai-gateway/pkg/identity/login"
	"github.com/spechtlabs/ai-gateway/pkg/mockprovider"
)

// keychain is an in-memory keychain.
type keychain struct {
	mutex  sync.Mutex
	secret string
}

func (keychain *keychain) Get(string, string) (string, error) {
	keychain.mutex.Lock()
	defer keychain.mutex.Unlock()

	if keychain.secret == "" {
		return "", keyring.ErrNotFound
	}

	return keychain.secret, nil
}

func (keychain *keychain) Set(_, _, secret string) error {
	keychain.mutex.Lock()
	defer keychain.mutex.Unlock()

	keychain.secret = secret

	return nil
}

func (keychain *keychain) Delete(string, string) error { return nil }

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
