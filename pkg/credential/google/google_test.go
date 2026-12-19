package google_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/credential/google"
	"github.com/spechtlabs/ai-gateway/pkg/credential/refresh"
)

func newAccount(t *testing.T, handler http.HandlerFunc) *google.Account {
	t.Helper()

	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	return google.New(google.WithMetadataURL(server.URL), google.WithAccessTokens(
		func(_ context.Context, scope string) (refresh.Token, humane.Error) {
			return refresh.Token{Value: "access:" + scope}, nil
		}))
}

func jwt(audience string, number int64) string {
	payload := fmt.Sprintf(`{"aud":%q,"exp":%d,"n":%d}`, audience, time.Now().Add(time.Hour).Unix(), number)

	return "e30." + base64.RawURLEncoding.EncodeToString([]byte(payload)) + ".sig"
}

func TestIdentityToken(t *testing.T) {
	t.Parallel()

	var calls atomic.Int64

	account := newAccount(t, func(writer http.ResponseWriter, request *http.Request) {
		if request.Header.Get("Metadata-Flavor") != "Google" || request.URL.Path != "/computeMetadata/v1/instance/service-accounts/default/identity" {
			writer.WriteHeader(http.StatusForbidden)

			return
		}

		_, _ = writer.Write([]byte(jwt(request.URL.Query().Get("audience"), calls.Add(1))))
	})

	tokens := map[string]bool{}

	for _, audience := range []string{"a", "a", "b"} {
		token, tokenErr := account.IdentityToken(audience).Token(t.Context())
		if tokenErr != nil {
			t.Fatal(tokenErr.Display())
		}

		tokens[token] = true
	}

	if len(tokens) != 2 || calls.Load() != 2 {
		t.Errorf("%d tokens after %d requests, want one per audience", len(tokens), calls.Load())
	}

	if fresh, tokenErr := account.FreshIdentityToken(t.Context(), "a"); tokenErr != nil || tokens[fresh] {
		t.Errorf("a used token was handed out again, error %v", tokenErr)
	}
}

func TestIdentityTokenHasToBeOne(t *testing.T) {
	t.Parallel()

	account := newAccount(t, func(writer http.ResponseWriter, _ *http.Request) { _, _ = writer.Write([]byte("<html>")) })

	if _, tokenErr := account.IdentityToken("a").Token(t.Context()); tokenErr == nil {
		t.Error("a web page passed as a token")
	}
}

func TestSecrets(t *testing.T) {
	t.Parallel()

	var (
		calls atomic.Int64
		now   atomic.Int64
	)

	now.Store(1_000_000)

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Header.Get("Authorization") != "Bearer access:"+google.ScopeCloudPlatform {
			writer.WriteHeader(http.StatusUnauthorized)

			return
		}

		switch request.URL.Path {
		case "/v1/projects/p/secrets/key/versions/latest:access":
			// The documented shape, with the CRC32C of "hunter2\n".
			_, _ = fmt.Fprintf(writer, `{"name":"projects/1/secrets/key/versions/%d","payload":{"data":"aHVudGVyMgo=","dataCrc32c":"%d"}}`, calls.Add(1), 3250045932)
		case "/v1/projects/p/secrets/damaged/versions/3:access":
			_, _ = writer.Write([]byte(`{"payload":{"data":"aHVudGVyMgo=","dataCrc32c":"1"}}`))
		default:
			writer.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)

	account := newAccount(t, http.NotFound)
	secrets := google.NewSecrets(account.AccessToken(google.ScopeCloudPlatform), google.WithSecretManagerURL(server.URL),
		google.WithSecretsClock(func() time.Time { return time.Unix(now.Load(), 0) }))

	read := func() string {
		token, tokenErr := secrets.Secret("p", "key", "").Token(t.Context())
		if tokenErr != nil {
			t.Fatal(tokenErr.Display())
		}

		return token
	}

	if secret := read(); secret != "hunter2" || read() != secret || calls.Load() != 1 {
		t.Errorf("secret = %q after %d requests", secret, calls.Load())
	}

	now.Add(6 * 60)
	read()

	for deadline := time.Now().Add(5 * time.Second); calls.Load() < 2 && time.Now().Before(deadline); {
		time.Sleep(time.Millisecond)
	}

	if calls.Load() != 2 {
		t.Error("the secret wasn't read again after five minutes")
	}

	for _, name := range []string{"damaged", "missing"} {
		if _, tokenErr := secrets.Secret("p", name, "3").Token(t.Context()); tokenErr == nil {
			t.Errorf("the %s secret was returned", name)
		}
	}
}

func TestDecrypt(t *testing.T) {
	t.Parallel()

	const key = "projects/p/locations/l/keyRings/r/cryptoKeys/k"

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var asked map[string][]byte
		if decodeErr := json.NewDecoder(request.Body).Decode(&asked); decodeErr != nil || request.URL.Path != "/v1/"+key+":decrypt" ||
			string(asked["ciphertext"]) != "sealed" || string(asked["additionalAuthenticatedData"]) != "context" {
			writer.WriteHeader(http.StatusBadRequest)

			return
		}

		_ = json.NewEncoder(writer).Encode(map[string][]byte{"plaintext": []byte("open")})
	}))
	t.Cleanup(server.Close)

	kms := google.NewKMS(newAccount(t, http.NotFound).AccessToken(google.ScopeCloudPlatform), key, google.WithKMSURL(server.URL))

	if plain, decryptErr := kms.Decrypt(t.Context(), []byte("sealed"), []byte("context")); decryptErr != nil || string(plain) != "open" {
		t.Errorf("plain = %q, error = %v", plain, decryptErr)
	}

	if _, decryptErr := kms.Decrypt(t.Context(), []byte("sealed"), nil); decryptErr == nil {
		t.Error("the additional data was ignored")
	}
}
