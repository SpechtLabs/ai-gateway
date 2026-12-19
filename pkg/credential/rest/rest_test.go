package rest_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/credential"
	"github.com/spechtlabs/ai-gateway/pkg/credential/rest"
)

// rotating returns another token after it was invalidated.
type rotating struct{ token string }

func (source *rotating) Token(context.Context) (string, humane.Error) { return source.token, nil }

func (source *rotating) Invalidate(string) bool {
	source.token = "new"

	return true
}

func TestRenewsOnce(t *testing.T) {
	t.Parallel()

	var got []string

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		got = append(got, request.Header.Get("Authorization"))

		if request.Header.Get("Authorization") != "Bearer new" {
			writer.WriteHeader(http.StatusUnauthorized)

			return
		}

		_, _ = writer.Write([]byte(`{"value": 1}`))
	}))
	t.Cleanup(server.Close)

	var answer struct{ Value int }
	if askErr := rest.New().JSON(t.Context(), rest.Request{URL: server.URL, Login: credential.NewBearer(&rotating{token: "old"})}, &answer); askErr != nil {
		t.Fatal(askErr.Display())
	}

	if answer.Value != 1 || len(got) != 2 {
		t.Errorf("answer %+v after %v", answer, got)
	}
}

func TestErrors(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		status  int
		body    string
		want    string
		without string
	}{
		{name: "oauth code", status: 400, body: `{"error":"invalid_grant","error_description":"secret-text"}`, want: "invalid_grant", without: "secret-text"},
		{name: "free text stays out", status: 400, body: `{"error":"the prompt was secret-text"}`, want: "status 400", without: "secret-text"},
		{name: "redirect", status: 302, want: "status 302"},
		{name: "too large", status: 200, body: strings.Repeat(" ", 2000), want: "larger"},
		{name: "not JSON", status: 200, body: `<html>`, want: "can't be read"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
				writer.Header().Set("Location", "/elsewhere")
				writer.WriteHeader(tc.status)
				_, _ = writer.Write([]byte(tc.body))
			}))
			t.Cleanup(server.Close)

			var answer map[string]any

			askErr := rest.New(rest.WithLimit(1000)).JSON(t.Context(), rest.Request{URL: server.URL + "?name=secret-text"}, &answer)
			if askErr == nil || !strings.Contains(askErr.Error(), tc.want) || (tc.without != "" && strings.Contains(askErr.Display(), tc.without)) {
				t.Errorf("error = %v, want %q", askErr, tc.want)
			}
		})
	}
}
