package azure_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/credential/azure"
)

type identity string

func (token identity) Token(context.Context) (string, humane.Error) { return string(token), nil }

func TestFederated(t *testing.T) {
	t.Parallel()

	var scopes []string

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/tenant/oauth2/v2.0/token" || request.PostFormValue("client_id") != "client" ||
			request.PostFormValue("grant_type") != "client_credentials" || request.PostFormValue("client_assertion") != "google-token" ||
			request.PostFormValue("client_assertion_type") != "urn:ietf:params:oauth:client-assertion-type:jwt-bearer" {
			writer.WriteHeader(http.StatusBadRequest)
			_, _ = writer.Write([]byte(`{"error":"invalid_client","error_description":"AADSTS..."}`))

			return
		}

		scopes = append(scopes, request.PostFormValue("scope"))
		_, _ = fmt.Fprintf(writer, `{"token_type":"Bearer","expires_in":3599,"access_token":"for %s"}`, request.PostFormValue("scope"))
	}))
	t.Cleanup(server.Close)

	app := azure.NewFederated("tenant", "client", identity("google-token"), azure.WithLoginURL(server.URL))

	for _, scope := range []string{"gpt", "claude", "gpt", "claude"} {
		token, tokenErr := app.Token(scope).Token(t.Context())
		if tokenErr != nil || token != "for "+scope {
			t.Errorf("token for %s = %q, error %v", scope, token, tokenErr)
		}
	}

	if !slices.Equal(scopes, []string{"gpt", "claude"}) {
		t.Errorf("asked for %v", scopes)
	}

	wrong := azure.NewFederated("tenant", "client", identity("other"), azure.WithLoginURL(server.URL))
	if _, tokenErr := wrong.Token("gpt").Token(t.Context()); tokenErr == nil {
		t.Error("a refused login returned a token")
	}
}

func TestLocal(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name, output string
		runErr       error
		want         string
	}{
		{name: "logged in", output: fmt.Sprintf(`{"accessToken":"local","expires_on":%d}`, time.Now().Add(time.Hour).Unix()), want: "local"},
		{name: "logged out", runErr: errors.New("exit status 1")},
		{name: "old CLI without a time zone", output: `{"accessToken":"local","expiresOn":"2026-12-17 12:00:00"}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var got []string

			app := azure.NewLocal("tenant", azure.WithRun(func(_ context.Context, arguments ...string) ([]byte, error) {
				got = arguments

				return []byte(tc.output), tc.runErr
			}))

			token, tokenErr := app.Token("scope").Token(t.Context())
			if token != tc.want || (tokenErr == nil) != (tc.want != "") {
				t.Errorf("token = %q, error = %v", token, tokenErr)
			}

			if want := []string{"account", "get-access-token", "--scope", "scope", "--output", "json", "--tenant", "tenant"}; !slices.Equal(got, want) {
				t.Errorf("az %v", got)
			}
		})
	}
}
