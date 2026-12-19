package oracle_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	humane "github.com/sierrasoftworks/humane-errors-go"

	signing "github.com/spechtlabs/ai-gateway/pkg/credential/oracle"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/provider"
	"github.com/spechtlabs/ai-gateway/pkg/provider/oracle"
)

type text string

func (key text) Token(context.Context) (string, humane.Error) { return string(key), nil }

func TestRoutes(t *testing.T) {
	t.Parallel()

	key, keyErr := rsa.GenerateKey(rand.Reader, 2048)
	if keyErr != nil {
		t.Fatal(keyErr)
	}

	login := signing.New(signing.Identity{Tenancy: "t", User: "u", Fingerprint: signing.Fingerprint(&key.PublicKey)},
		text(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})))

	cases := []struct {
		format    protocol.Format
		operation protocol.Operation
		want      string
	}{
		{format: protocol.FormatChat, want: "/openai/v1/chat/completions"},
		{format: protocol.FormatResponses, operation: protocol.OperationGenerate, want: "/openai/v1/responses"},
		{format: protocol.FormatResponses, operation: protocol.OperationCompact, want: "/openai/v1/responses/compact"},
		{format: protocol.FormatMessages},
	}

	for _, tc := range cases {
		var got *http.Request

		server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, request *http.Request) { got = request }))

		client := oracle.New("us-chicago-1", "ocid1.compartment.example", login, oracle.WithBaseURL(server.URL), oracle.WithProject("ocid1.project.example"))

		response, callErr := client.Call(t.Context(), provider.Call{Format: tc.format, Operation: tc.operation, Body: []byte(`{}`)})
		if callErr == nil {
			_ = response.Body.Close()
		}

		server.Close()

		if tc.want == "" {
			if callErr == nil {
				t.Errorf("%s was sent", tc.format)
			}

			continue
		}

		if callErr != nil || got.URL.Path != tc.want || got.Header.Get("CompartmentId") != "ocid1.compartment.example" ||
			got.Header.Get("OpenAI-Project") != "ocid1.project.example" || !strings.HasPrefix(got.Header.Get("Authorization"), `Signature version="1",keyId="t/u/`+signing.Fingerprint(&key.PublicKey)+`"`) {
			t.Errorf("%s %s: got %+v, error %v", tc.format, tc.operation, got, callErr)
		}
	}
}
