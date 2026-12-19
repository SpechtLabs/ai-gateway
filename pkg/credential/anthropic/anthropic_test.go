package anthropic_test

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"testing"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/credential/anthropic"
)

func TestExchange(t *testing.T) {
	t.Parallel()

	used := map[string]bool{}
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var asked map[string]string
		if decodeErr := json.NewDecoder(request.Body).Decode(&asked); decodeErr != nil {
			t.Error(decodeErr)
		}

		assertion := asked["assertion"]
		delete(asked, "assertion")

		want := map[string]string{
			"grant_type": "urn:ietf:params:oauth:grant-type:jwt-bearer", "federation_rule_id": "fdrl_1", "organization_id": "org", "service_account_id": "svac_1",
		}

		if !maps.Equal(asked, want) || used[assertion] {
			writer.WriteHeader(http.StatusBadRequest)
			_, _ = writer.Write([]byte(`{"error":"invalid_grant"}`))

			return
		}

		used[assertion] = true
		_, _ = fmt.Fprintf(writer, `{"access_token":"token for %s","token_type":"Bearer","expires_in":3600,"scope":"workspace:inference"}`, assertion)
	}))
	t.Cleanup(server.Close)

	count := 0
	source := anthropic.New(anthropic.Federation{Organization: "org", Rule: "fdrl_1", ServiceAccount: "svac_1"},
		func(_ context.Context, audience string) (string, humane.Error) {
			count++

			return fmt.Sprintf("%s#%d", audience, count), nil
		}, anthropic.WithTokenURL(server.URL))

	for range 2 {
		if token, tokenErr := source.Token(t.Context()); tokenErr != nil || token != "token for https://api.anthropic.com#1" {
			t.Errorf("token = %q, error = %v", token, tokenErr)
		}
	}

	source.Invalidate("token for https://api.anthropic.com#1")

	// A second exchange needs another identity token.
	if token, tokenErr := source.Token(t.Context()); tokenErr != nil || token != "token for https://api.anthropic.com#2" {
		t.Errorf("token = %q, error = %v", token, tokenErr)
	}
}
