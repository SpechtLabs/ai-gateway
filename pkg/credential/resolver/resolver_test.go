package resolver_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/credential"
	"github.com/spechtlabs/ai-gateway/pkg/credential/anthropic"
	"github.com/spechtlabs/ai-gateway/pkg/credential/azure"
	"github.com/spechtlabs/ai-gateway/pkg/credential/google"
	"github.com/spechtlabs/ai-gateway/pkg/credential/refresh"
	"github.com/spechtlabs/ai-gateway/pkg/credential/resolver"
)

func newResolver(t *testing.T) *resolver.Resolver {
	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/v1/projects/p/secrets/key/versions/2:access" {
			writer.WriteHeader(http.StatusNotFound)

			return
		}

		_, _ = writer.Write([]byte(`{"payload":{"data":"bWFuYWdlZA=="}}`))
	}))
	t.Cleanup(server.Close)

	account := google.New(google.WithAccessTokens(func(_ context.Context, scope string) (refresh.Token, humane.Error) {
		return refresh.Token{Value: scope}, nil
	}))
	lookup := func(name string) (string, bool) { return "value of " + name, true }

	return resolver.New(lookup, account,
		resolver.WithSecrets(google.NewSecrets(account.AccessToken(google.ScopeCloudPlatform), google.WithSecretManagerURL(server.URL))),
		resolver.WithAzure(azure.WithRun(func(_ context.Context, arguments ...string) ([]byte, error) {
			return []byte(`{"accessToken":"` + strings.Join(arguments, " ") + `","expires_on":99999999999}`), nil
		})))
}

func TestSource(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "key")
	if writeErr := os.WriteFile(path, []byte("mounted\n"), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}

	cases := map[string]string{
		"env://KEY":         "value of KEY",
		"file://" + path:    "mounted",
		"gcp-sm://p/key/2":  "managed",
		"gcp-iam://":        google.ScopeSQLLogin,
		"azure://?scope=s":  "account get-access-token --scope s --output json",
		"azure://t?scope=s": "account get-access-token --scope s --output json --tenant t",
	}

	known := newResolver(t)

	// For Redis the platform's identity is a token with another scope, and
	// every other reference means what it means elsewhere.
	for reference, want := range map[string]string{"gcp-iam://": google.ScopeCloudPlatform, "env://KEY": "value of KEY"} {
		source, sourceErr := known.Memorystore(reference)
		if sourceErr != nil {
			t.Fatalf("Memorystore(%s): %s", reference, sourceErr.Display())
		}

		if token, tokenErr := source.Token(t.Context()); tokenErr != nil || token != want {
			t.Errorf("Memorystore(%s) = %q, want %q, error %v", reference, token, want, tokenErr)
		}
	}

	if _, sourceErr := known.Memorystore("nothing"); sourceErr == nil {
		t.Error("Memorystore accepted a reference without a scheme")
	}

	for reference, want := range cases {
		source, sourceErr := known.Source(reference)
		if sourceErr != nil {
			t.Errorf("%s: %s", reference, sourceErr.Display())

			continue
		}

		if token, tokenErr := source.Token(t.Context()); tokenErr != nil || token != want {
			t.Errorf("%s = %q, want %q, error %v", reference, token, want, tokenErr)
		}
	}
}

func TestReferences(t *testing.T) {
	t.Parallel()

	cases := map[string]bool{
		"anthropic-wif://org/fdrl_1?serviceAccount=svac_1": true,
		"anthropic-wif://org/fdrl_1?identity=kubernetes":   true,
		"anthropic-wif://org/fdrl_1?identity=secret-text":  false,
		"azure://tenant/client?scope=s":                    true,
		"gcp-id://audience":                                true,
		"gcp-sm://p/key":                                   true,
		"secret-text":                                      false,
		"secret-text://x":                                  false,
		"gcp-sm://secret-text":                             false,
		"gcp-sm://p/key?alt=secret-text":                   false,
		"gcp-id://":                                        false,
		"anthropic-wif://secret-text":                      false,
		"azure://tenant/client":                            false,
	}

	known := newResolver(t)

	for reference, valid := range cases {
		_, sourceErr := known.Source(reference)
		if (sourceErr == nil) != valid {
			t.Errorf("%s: error = %v", reference, sourceErr)
		}

		if sourceErr != nil && strings.Contains(sourceErr.Display(), "secret-text") {
			t.Errorf("the error repeats the reference: %s", sourceErr.Display())
		}
	}
}

// Anthropic accepts an identity token once. The provider's client and the
// proof of retention both log in, so they have to share one source, or the
// second one would trade a file the first one already used.
func TestAnthropic(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "token")
	if writeErr := os.WriteFile(path, []byte("first\n"), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}

	used := map[string]bool{}
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var asked map[string]string
		if decodeErr := json.NewDecoder(request.Body).Decode(&asked); decodeErr != nil {
			t.Error(decodeErr)
		}

		if used[asked["assertion"]] || asked["workspace_id"] != "wrkspc_1" {
			writer.WriteHeader(http.StatusUnauthorized)

			return
		}

		used[asked["assertion"]] = true
		_, _ = writer.Write([]byte(`{"access_token":"token for ` + asked["assertion"] + `","expires_in":3600}`))
	}))
	t.Cleanup(server.Close)

	known := resolver.New(func(string) (string, bool) { return "", false }, google.New(), resolver.WithAnthropic(anthropic.WithTokenURL(server.URL)))
	federation := anthropic.Federation{Organization: "org", Rule: "fdrl_1", Workspace: "wrkspc_1"}

	for range 2 {
		source, sourceErr := known.Anthropic(federation, "file://"+path)
		if sourceErr != nil {
			t.Fatal(sourceErr.Display())
		}

		if token, tokenErr := source.Token(t.Context()); tokenErr != nil || token != "token for first" {
			t.Errorf("token = %q, error %v", token, tokenErr)
		}
	}

	// The file is read for every exchange, so a rotated token counts.
	if writeErr := os.WriteFile(path, []byte("second\n"), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}

	source, _ := known.Anthropic(federation, "file://"+path)
	source.(credential.Invalidator).Invalidate("token for first")

	if token, tokenErr := source.Token(t.Context()); tokenErr != nil || token != "token for second" {
		t.Errorf("token after the rotation = %q, error %v", token, tokenErr)
	}

	for identity, valid := range map[string]bool{
		"google": true, "kubernetes": true, "spiffe": true, "file:///var/run/secrets/anthropic.com/token": true,
		"": false, "env://TOKEN": false, "file://relative": false, "secret-text": false,
	} {
		_, sourceErr := known.Anthropic(federation, identity)
		if (sourceErr == nil) != valid || resolver.KnownIdentity(identity) != valid {
			t.Errorf("identity %q: error = %v", identity, sourceErr)
		}

		if sourceErr != nil && strings.Contains(sourceErr.Display(), "secret-text") {
			t.Errorf("the error repeats the identity: %s", sourceErr.Display())
		}
	}
}
