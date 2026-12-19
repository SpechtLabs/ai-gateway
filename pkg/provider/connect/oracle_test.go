package connect_test

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/credential/google"
	signing "github.com/spechtlabs/ai-gateway/pkg/credential/oracle"
	"github.com/spechtlabs/ai-gateway/pkg/credential/resolver"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/provider"
	"github.com/spechtlabs/ai-gateway/pkg/provider/connect"
)

// received is a request as the server saw it, checked the way Oracle Cloud
// does: the signature covers the headers that arrived, and the hash is the
// one of the body that arrived.
type received struct {
	header http.Header
	valid  bool
}

func verify(t *testing.T, key *rsa.PublicKey, request *http.Request) received {
	t.Helper()

	body, readErr := io.ReadAll(request.Body)
	if readErr != nil {
		t.Error(readErr)
	}

	parts := regexp.MustCompile(`^Signature version="1",keyId="([^"]+)",algorithm="rsa-sha256",headers="([^"]+)",signature="([^"]+)"$`).
		FindStringSubmatch(request.Header.Get("Authorization"))
	if len(parts) != 4 {
		return received{header: request.Header}
	}

	lines := []string{}

	for name := range strings.FieldsSeq(parts[2]) {
		switch name {
		case "(request-target)":
			lines = append(lines, name+": "+strings.ToLower(request.Method)+" "+request.URL.RequestURI())
		case "host":
			lines = append(lines, name+": "+request.Host)
		case "content-length":
			lines = append(lines, name+": "+request.Header.Get("Content-Length"))
		default:
			lines = append(lines, name+": "+request.Header.Get(name))
		}
	}

	bodyHash := sha256.Sum256(body)
	signed := sha256.Sum256([]byte(strings.Join(lines, "\n")))
	signature, decodeErr := base64.StdEncoding.DecodeString(parts[3])

	valid := decodeErr == nil && rsa.VerifyPKCS1v15(key, crypto.SHA256, signed[:], signature) == nil &&
		parts[2] == "date (request-target) host content-length content-type x-content-sha256" &&
		parts[1] == "ocid1.tenancy.oc1..a/ocid1.user.oc1..b/"+signing.Fingerprint(key) &&
		request.Header.Get("X-Content-Sha256") == base64.StdEncoding.EncodeToString(bodyHash[:])

	return received{header: request.Header, valid: valid}
}

func TestOracleSignsRequests(t *testing.T) {
	t.Parallel()

	key, keyErr := rsa.GenerateKey(rand.Reader, 2048)
	if keyErr != nil {
		t.Fatal(keyErr)
	}

	var got received

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		// net/http moves this header into a field.
		request.Header.Set("Content-Length", strconv.FormatInt(request.ContentLength, 10))

		got = verify(t, &key.PublicKey, request)

		_, _ = writer.Write([]byte(`{}`))
	}))
	defer server.Close()

	encoded := string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))
	account := google.New()
	connector := connect.New(resolver.New(func(name string) (string, bool) { return encoded, name == "OCI_KEY" }, account), account, false)

	upstream := config.Upstream{
		Type: config.UpstreamOracle, Region: "us-chicago-1", BaseURL: server.URL, Compartment: "ocid1.compartment.oc1..c", Project: "ocid1.generativeaiproject.oc1..d",
		Signing: config.Signing{Tenancy: "ocid1.tenancy.oc1..a", User: "ocid1.user.oc1..b", Fingerprint: signing.Fingerprint(&key.PublicKey), PrivateKey: "env://OCI_KEY"},
	}

	client, sources, connectErr := connector.Provider(upstream)
	if connectErr != nil {
		t.Fatal(connectErr.Display())
	}

	for _, source := range sources {
		if _, checkErr := source.Token(t.Context()); checkErr != nil {
			t.Fatal(checkErr.Display())
		}
	}

	response, callErr := client.Call(t.Context(), provider.Call{Format: protocol.FormatResponses, Body: []byte(`{"model":"xai.grok-5","input":"hi"}`)})
	if callErr != nil {
		t.Fatal(callErr.Display())
	}

	_ = response.Body.Close()

	if !got.valid || got.header.Get("Opc-Compartment-Id") != upstream.Compartment || got.header.Get("OpenAI-Project") != upstream.Project {
		t.Errorf("the server can't accept the request: valid = %v, headers = %v", got.valid, got.header)
	}

	// A key that doesn't belong to the fingerprint stops the start.
	upstream.Signing.Fingerprint = "00:11"

	_, sources, connectErr = connector.Provider(upstream)
	if connectErr != nil || len(sources) != 1 {
		t.Fatalf("%d sources, %v", len(sources), connectErr)
	}

	if _, checkErr := sources[0].Token(t.Context()); checkErr == nil {
		t.Error("the wrong fingerprint went unnoticed")
	}
}
