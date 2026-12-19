package remote_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/config/remote"
	"github.com/spechtlabs/ai-gateway/pkg/credential"
	"github.com/spechtlabs/ai-gateway/pkg/credential/static"
)

func TestRead(t *testing.T) {
	t.Parallel()

	storage := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch {
		case request.Header.Get("Authorization") != "Bearer token":
			writer.WriteHeader(http.StatusUnauthorized)
		case request.URL.EscapedPath() == "/storage/v1/b/bucket/o/dir%2Fconfig.yaml" && request.FormValue("alt") == "media":
			_, _ = writer.Write([]byte("generation " + request.FormValue("generation")))
		case request.URL.EscapedPath() == "/storage/v1/b/secret/o/config.yaml":
			writer.WriteHeader(http.StatusForbidden)
		default:
			writer.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(storage.Close)

	local := filepath.Join(t.TempDir(), "config.yaml")
	if writeErr := os.WriteFile(local, []byte("local"), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}

	cases := []struct {
		name        string
		reference   string
		want        string
		wantErr     bool
		wantMissing bool
	}{
		{name: "file", reference: local, want: "local"},
		{name: "no file", reference: local + ".gone", wantErr: true, wantMissing: true},
		{name: "object", reference: "gs://bucket/dir/config.yaml", want: "generation "},
		{name: "object with a generation", reference: "gs://bucket/dir/config.yaml#17", want: "generation 17"},
		{name: "no object", reference: "gs://bucket/gone.yaml", wantErr: true, wantMissing: true},
		{name: "no access", reference: "gs://secret/config.yaml", wantErr: true},
		{name: "only a bucket", reference: "gs://bucket", wantErr: true},
	}

	reader := remote.New(credential.NewBearer(static.New("env://TOKEN", func(string) (string, bool) { return "token", true })), remote.WithStorageURL(storage.URL))

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got, readErr := reader.Read(t.Context(), tc.reference)
			if (readErr != nil) != tc.wantErr || string(got) != tc.want {
				t.Fatalf("Read() = %q, %v", got, readErr)
			}

			if missing := readErr != nil && errors.Is(readErr, remote.ErrMissing); missing != tc.wantMissing {
				t.Errorf("missing = %t, want %t", missing, tc.wantMissing)
			}
		})
	}
}

func TestNear(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct{ file, path, want string }{
		{"/etc/aigw/aigw.yaml", "limits.csv", "/etc/aigw/limits.csv"},
		{"/etc/aigw/aigw.yaml", "/srv/limits.csv", "/srv/limits.csv"},
		{"/etc/aigw/aigw.yaml", "gs://b/limits.csv", "gs://b/limits.csv"},
		{"/etc/aigw/aigw.yaml", "", ""},
		{"gs://b/aigw.yaml", "limits.csv", "limits.csv"},
	} {
		if got := remote.Near(tc.file, tc.path); got != tc.want {
			t.Errorf("Near(%q, %q) = %q, want %q", tc.file, tc.path, got, tc.want)
		}
	}
}
