package gateway_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/client/gateway"
)

func TestClient(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch {
		case request.URL.Path == "/.well-known/ai-gateway":
			_, _ = writer.Write([]byte(`{"gateway":"https://ai.example.com","signIn":{"issuer":"https://login.example.com","clientId":"cli","scopes":["openid"],"token":"access"}}`))
		case request.URL.Path == "/v1/models" && request.Header.Get("Authorization") == "Bearer good":
			_, _ = writer.Write([]byte(`{"data":[{"id":"claude-opus-5-5","display_name":"Claude Opus 5.5","description":"Hard problems."},{"id":"gpt-6.1-sol"}]}`))
		default:
			writer.WriteHeader(http.StatusUnauthorized)
			_, _ = writer.Write([]byte(`{"error":{"message":"Sign in first."}}`))
		}
	}))
	t.Cleanup(server.Close)

	client, clientErr := gateway.New(server.URL + "/")
	if clientErr != nil {
		t.Fatal(clientErr.Display())
	}

	if client.Address() != server.URL {
		t.Errorf("the address = %q, want it without the slash", client.Address())
	}

	found, discoverErr := client.Discover(t.Context())
	if discoverErr != nil || found.SignIn == nil || found.SignIn.ClientID != "cli" || found.Gateway != "https://ai.example.com" {
		t.Errorf("discovery = %+v, %v", found, discoverErr)
	}

	models, modelsErr := client.Models(t.Context(), "good")
	if modelsErr != nil || len(models) != 2 || models[0].DisplayName != "Claude Opus 5.5" || models[1].ID != "gpt-6.1-sol" {
		t.Errorf("models = %+v, %v", models, modelsErr)
	}

	// Without a valid token the gateway names no model, and the error says so.
	if refused, refusedErr := client.Models(t.Context(), "bad"); refusedErr == nil || len(refused) != 0 {
		t.Errorf("with a bad token = %+v, %v", refused, refusedErr)
	}
}

func TestNew(t *testing.T) {
	t.Parallel()

	for address, want := range map[string]string{
		"ai.example.com": "https://ai.example.com", "https://ai.example.com/": "https://ai.example.com", "http://localhost:8080": "http://localhost:8080",
	} {
		client, clientErr := gateway.New(address)
		if clientErr != nil || client.Address() != want {
			t.Errorf("New(%q) = %v, %v, want %q", address, client, clientErr, want)
		}
	}

	if _, clientErr := gateway.New(""); clientErr == nil {
		t.Error("an empty address was accepted")
	}
}
