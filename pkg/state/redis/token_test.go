package redis_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	goredis "github.com/redis/go-redis/v9"

	"github.com/spechtlabs/ai-gateway/pkg/credential/google"
	"github.com/spechtlabs/ai-gateway/pkg/state/redis"
)

// metadata is a metadata server of Google Cloud, as far as the application
// default credentials ask it.
type metadata struct {
	mutex  sync.Mutex
	token  string
	scopes []string
}

func (server *metadata) issue(token string) {
	server.mutex.Lock()
	defer server.mutex.Unlock()

	server.token = token
}

func (server *metadata) asked() []string {
	server.mutex.Lock()
	defer server.mutex.Unlock()

	return slices.Clone(server.scopes)
}

func (server *metadata) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	writer.Header().Set("Metadata-Flavor", "Google")

	if !strings.HasSuffix(request.URL.Path, "/token") {
		_, _ = writer.Write([]byte("test-project"))

		return
	}

	server.mutex.Lock()
	defer server.mutex.Unlock()

	server.scopes = append(server.scopes, request.URL.Query().Get("scopes"))

	// Two seconds, so that the test sees the next token soon.
	_ = json.NewEncoder(writer).Encode(map[string]any{"access_token": server.token, "expires_in": 2, "token_type": "Bearer"})
}

// connectionsOf returns the IDs of the connections to the server, without
// the one that asks.
func connectionsOf(t *testing.T, admin *goredis.Client) []string {
	t.Helper()

	connection := admin.Conn()
	defer func() { _ = connection.Close() }()

	own, ownErr := connection.ClientID(t.Context()).Result()
	if ownErr != nil {
		t.Fatal(ownErr)
	}

	list, listErr := connection.ClientList(t.Context()).Result()
	if listErr != nil {
		t.Fatal(listErr)
	}

	var found []string

	for line := range strings.Lines(list) {
		id, _, _ := strings.Cut(strings.TrimPrefix(line, "id="), " ")
		if id != "" && id != strconv.FormatInt(own, 10) {
			found = append(found, id)
		}
	}

	return found
}

// TestSignInWithATokenOfThePlatform signs in the way Memorystore with IAM
// authorization wants it: the user is "default" and the password is the
// access token of the service account. The token comes from a metadata
// server through the application default credentials, as on Cloud Run, and
// the Valkey checks it. The token then changes and the old one stops being a
// password, as it does when it expires: the gateway has to keep working, on
// connections that signed in with the new one.
func TestSignInWithATokenOfThePlatform(t *testing.T) {
	issuer := &metadata{token: "first-token"}
	server := httptest.NewServer(issuer)
	t.Cleanup(server.Close)

	// Nothing of the developer may answer instead of the metadata server.
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", "")
	t.Setenv("GCE_METADATA_HOST", strings.TrimPrefix(server.URL, "http://"))

	address := startServer(t, nil, "--requirepass", "first-token")

	admin := goredis.NewClient(&goredis.Options{Addr: address, Password: "first-token"})
	t.Cleanup(func() { _ = admin.Close() })

	const maxAge = 500 * time.Millisecond

	store := redis.New(redis.Settings{
		Address: address, Username: redis.TokenUser, MaxAge: maxAge,
		Password: google.New().AccessToken(google.ScopeCloudPlatform).Token,
	})
	t.Cleanup(func() { _ = store.Close() })

	if _, readyErr := store.Ready(t.Context()); readyErr != nil {
		t.Fatalf("the token was not accepted: %s", readyErr.Display())
	}

	if asked := issuer.asked(); len(asked) == 0 || asked[0] != google.ScopeCloudPlatform {
		t.Errorf("the token was asked for with the scopes %q, want %q", asked, google.ScopeCloudPlatform)
	}

	// The Valkey does check: another password gets nowhere.
	stranger := redis.New(redis.Settings{Address: address, Username: redis.TokenUser, Password: fixed("not-a-token")})
	t.Cleanup(func() { _ = stranger.Close() })

	if _, readyErr := stranger.Ready(t.Context()); readyErr == nil {
		t.Fatal("a wrong token was accepted")
	}

	before := connectionsOf(t, admin)
	if len(before) == 0 {
		t.Fatal("the store has no connection")
	}

	issuer.issue("second-token")

	if setErr := admin.ConfigSet(t.Context(), "requirepass", "second-token").Err(); setErr != nil {
		t.Fatal(setErr)
	}

	// Longer than the token lives and than a connection may get.
	time.Sleep(3 * time.Second)

	for range 20 {
		if _, readyErr := store.Ready(t.Context()); readyErr != nil {
			t.Fatalf("after the token changed: %s", readyErr.Display())
		}
	}

	after := connectionsOf(t, admin)
	if len(after) == 0 {
		t.Fatal("the store has no connection after the token changed")
	}

	for _, id := range after {
		if slices.Contains(before, id) {
			t.Errorf("connection %s is older than %s and never signed in again", id, maxAge)
		}
	}
}
