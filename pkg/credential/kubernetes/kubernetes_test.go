package kubernetes_test

import (
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/credential/kubernetes"
)

// token is a service account token as far as the gateway reads it: the
// signature is the API server's business.
func token(subject string) string {
	payload, _ := json.Marshal(map[string]string{"sub": subject})

	return "e30." + base64.RawURLEncoding.EncodeToString(payload) + ".signature"
}

// mount writes what the kubelet mounts into a pod.
func mount(t *testing.T, server *httptest.Server, own string) string {
	t.Helper()

	directory := t.TempDir()
	authority := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})

	for name, content := range map[string][]byte{"ca.crt": authority, "token": []byte(own + "\n")} {
		if content == nil {
			continue
		}

		if writeErr := os.WriteFile(filepath.Join(directory, name), content, 0o600); writeErr != nil {
			t.Fatal(writeErr)
		}
	}

	return directory
}

func TestIdentityToken(t *testing.T) {
	t.Parallel()

	own := token("system:serviceaccount:ai-gateway:aigw")

	cases := []struct {
		name    string
		own     string
		status  int
		answer  string
		want    string
		wantErr string
	}{
		{name: "a new token", own: own, status: http.StatusCreated, answer: `{"status":{"token":"fresh","expirationTimestamp":"2027-01-01T00:10:00Z"}}`, want: "fresh"},
		{name: "no permission", own: own, status: http.StatusForbidden, answer: `{"kind":"Status"}`, wantErr: "`serviceaccounts/token`, limited to the resource name \"aigw\""},
		{name: "an error of the cluster", own: own, status: http.StatusInternalServerError, answer: `{}`, wantErr: "status 500"},
		{name: "an answer without a token", own: own, status: http.StatusCreated, answer: `{"status":{}}`, wantErr: "holds no identity token"},
		{name: "a token of somebody else", own: token("alice"), wantErr: "doesn't name a service account"},
		{name: "no token at all", own: "opaque", wantErr: "doesn't name a service account"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				body, _ := io.ReadAll(request.Body)

				var asked struct {
					Kind string `json:"kind"`
					Spec struct {
						Audiences         []string `json:"audiences"`
						ExpirationSeconds int64    `json:"expirationSeconds"`
					} `json:"spec"`
				}

				if decodeErr := json.Unmarshal(body, &asked); decodeErr != nil {
					t.Error(decodeErr)
				}

				if request.Method != http.MethodPost || request.URL.Path != "/api/v1/namespaces/ai-gateway/serviceaccounts/aigw/token" ||
					request.Header.Get("Authorization") != "Bearer "+own || asked.Kind != "TokenRequest" ||
					len(asked.Spec.Audiences) != 1 || asked.Spec.Audiences[0] != "https://api.anthropic.com" || asked.Spec.ExpirationSeconds != 600 {
					t.Errorf("request = %s %s, %s", request.Method, request.URL.Path, body)
				}

				writer.WriteHeader(tc.status)
				_, _ = writer.Write([]byte(tc.answer))
			}))
			t.Cleanup(server.Close)

			account := kubernetes.New(func(string) (string, bool) { return "", false },
				kubernetes.WithDirectory(mount(t, server, tc.own)), kubernetes.WithAddress(server.URL))

			got, tokenErr := account.IdentityToken(t.Context(), "https://api.anthropic.com")
			if got != tc.want || (tokenErr != nil) != (tc.wantErr != "") || (tokenErr != nil && !strings.Contains(tokenErr.Display(), tc.wantErr)) {
				t.Errorf("IdentityToken() = %q, %v\nwant %q, %q", got, tokenErr, tc.want, tc.wantErr)
			}
		})
	}
}

// The kubelet tells every pod where the API server is.
func TestAddressFromTheEnvironment(t *testing.T) {
	t.Parallel()

	server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusCreated)
		_, _ = writer.Write([]byte(`{"status":{"token":"fresh"}}`))
	}))
	t.Cleanup(server.Close)

	host, port, _ := strings.Cut(strings.TrimPrefix(server.URL, "https://"), ":")
	directory := mount(t, server, token("system:serviceaccount:ai-gateway:aigw"))

	cases := []struct {
		name        string
		environment map[string]string
		directory   string
		wantErr     string
	}{
		{name: "in a pod", environment: map[string]string{"KUBERNETES_SERVICE_HOST": host, "KUBERNETES_SERVICE_PORT_HTTPS": port}, directory: directory},
		{name: "an older cluster", environment: map[string]string{"KUBERNETES_SERVICE_HOST": host, "KUBERNETES_SERVICE_PORT": port}, directory: directory},
		{name: "outside of a cluster", directory: directory, wantErr: "doesn't run in a Kubernetes pod"},
		{name: "without a mounted token", environment: map[string]string{"KUBERNETES_SERVICE_HOST": host, "KUBERNETES_SERVICE_PORT_HTTPS": port}, directory: t.TempDir(), wantErr: "service account token can't be read"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			account := kubernetes.New(func(name string) (string, bool) {
				value, set := tc.environment[name]

				return value, set
			}, kubernetes.WithDirectory(tc.directory))

			got, tokenErr := account.IdentityToken(t.Context(), "https://api.anthropic.com")
			if (tokenErr != nil) != (tc.wantErr != "") || (tokenErr != nil && !strings.Contains(tokenErr.Display(), tc.wantErr)) || (tokenErr == nil && got != "fresh") {
				t.Errorf("IdentityToken() = %q, %v\nwant error %q", got, tokenErr, tc.wantErr)
			}
		})
	}
}
