package oracle_test

import (
	"context"
	"crypto"
	"crypto/md5"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/credential/oracle"
)

type text string

func (key text) Token(context.Context) (string, humane.Error) { return string(key), nil }

// The signing strings follow the two examples in Oracle's documentation,
// which shows them but no signature to compare with.
func TestApply(t *testing.T) {
	t.Parallel()

	key, keyErr := rsa.GenerateKey(rand.Reader, 2048)
	if keyErr != nil {
		t.Fatal(keyErr)
	}

	pkcs8, marshalErr := x509.MarshalPKCS8PrivateKey(key)
	if marshalErr != nil {
		t.Fatal(marshalErr)
	}

	encodings := map[string][]byte{"RSA PRIVATE KEY": x509.MarshalPKCS1PrivateKey(key), "PRIVATE KEY": pkcs8}
	cases := []struct {
		name, method, url, body, headers, want string
	}{
		{
			name: "get", method: http.MethodGet, url: "https://iaas.us-phoenix-1.oraclecloud.com/20160918/instances?availabilityDomain=Pjwf%3A%20PHX-AD-1",
			headers: "date (request-target) host",
			want: "date: Sun, 05 Jan 2014 21:31:40 GMT\n(request-target): get /20160918/instances?availabilityDomain=Pjwf%3A%20PHX-AD-1\n" +
				"host: iaas.us-phoenix-1.oraclecloud.com",
		},
		{
			name: "post", method: http.MethodPost, url: "https://iaas.us-phoenix-1.oraclecloud.com/20160918/volumeAttachments", body: "{}",
			headers: "date (request-target) host content-length content-type x-content-sha256",
			want: "date: Sun, 05 Jan 2014 21:31:40 GMT\n(request-target): post /20160918/volumeAttachments\nhost: iaas.us-phoenix-1.oraclecloud.com\n" +
				"content-length: 2\ncontent-type: application/json\nx-content-sha256: RBNvo1WzZ4oRRq0W9+hknpT7T8If536DEMBg9hyq/4o=",
		},
	}

	for _, tc := range cases {
		for kind, der := range encodings {
			t.Run(tc.name+" "+kind, func(t *testing.T) {
				t.Parallel()

				login := oracle.New(oracle.Identity{Tenancy: "tenancy", User: "user", Fingerprint: strings.ToUpper(fingerprintOf(t, key))},
					text(pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: der})),
					oracle.WithClock(func() time.Time { return time.Date(2014, 1, 5, 21, 31, 40, 0, time.UTC) }))

				request, requestErr := http.NewRequestWithContext(t.Context(), tc.method, tc.url, strings.NewReader(tc.body))
				if requestErr != nil {
					t.Fatal(requestErr)
				}

				request.Header.Set("Content-Type", "application/json")

				if applyErr := login.Apply(t.Context(), request, []byte(tc.body)); applyErr != nil {
					t.Fatal(applyErr.Display())
				}

				parts := regexp.MustCompile(`^Signature version="1",keyId="tenancy/user/[0-9A-F:]{47}",algorithm="rsa-sha256",headers="([^"]+)",signature="([^"]+)"$`).
					FindStringSubmatch(request.Header.Get("Authorization"))
				if len(parts) != 3 || parts[1] != tc.headers {
					t.Fatalf("authorization = %s", request.Header.Get("Authorization"))
				}

				signature, decodeErr := base64.StdEncoding.DecodeString(parts[2])
				hash := sha256.Sum256([]byte(tc.want))

				if verifyErr := rsa.VerifyPKCS1v15(&key.PublicKey, crypto.SHA256, hash[:], signature); decodeErr != nil || verifyErr != nil {
					t.Errorf("the signature is not for the documented string: %v", verifyErr)
				}
			})
		}
	}
}

func TestBadKey(t *testing.T) {
	t.Parallel()

	request, requestErr := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://example.com", http.NoBody)
	if requestErr != nil {
		t.Fatal(requestErr)
	}

	for _, key := range []text{"secret-text", "-----BEGIN PRIVATE KEY-----\nc2VjcmV0\n-----END PRIVATE KEY-----\n"} {
		applyErr := oracle.New(oracle.Identity{}, key).Apply(t.Context(), request, nil)
		if applyErr == nil || strings.Contains(applyErr.Display(), "secret-text") {
			t.Errorf("error = %v", applyErr)
		}
	}
}

// The console shows the fingerprint next to the key, so a wrong pair is a
// mistake in the configuration that should show at the start.
func TestFingerprint(t *testing.T) {
	t.Parallel()

	key, keyErr := rsa.GenerateKey(rand.Reader, 2048)
	if keyErr != nil {
		t.Fatal(keyErr)
	}

	encoded := text(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))

	if _, checkErr := oracle.New(oracle.Identity{Fingerprint: fingerprintOf(t, key)}, encoded).Checked().Token(t.Context()); checkErr != nil {
		t.Error(checkErr.Display())
	}

	wrong := oracle.New(oracle.Identity{Fingerprint: "00:11"}, encoded)
	if _, checkErr := wrong.Checked().Token(t.Context()); checkErr == nil || !strings.Contains(checkErr.Display(), fingerprintOf(t, key)) {
		t.Errorf("error = %v", checkErr)
	}

	request, requestErr := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://example.com", http.NoBody)
	if requestErr != nil {
		t.Fatal(requestErr)
	}

	if applyErr := wrong.Apply(t.Context(), request, nil); applyErr == nil || request.Header.Get("Authorization") != "" {
		t.Error("a request was signed with a key that doesn't belong to the fingerprint")
	}
}

// fingerprintOf is what the console of Oracle Cloud shows for the key.
func fingerprintOf(t *testing.T, key *rsa.PrivateKey) string {
	t.Helper()

	public, marshalErr := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if marshalErr != nil {
		t.Fatal(marshalErr)
	}

	hash := md5.Sum(public)

	return strings.ReplaceAll(fmt.Sprintf("% x", hash), " ", ":")
}
