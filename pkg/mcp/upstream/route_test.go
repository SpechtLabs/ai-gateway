package upstream_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/mcp/dial"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/mock"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/upstream"
)

// tokens hands out a token and records who the rules said it is for.
type tokens struct {
	audience atomic.Value
}

// Token implements upstream.Grants.
func (tokens *tokens) Token(ctx context.Context, _, _ string) (string, humane.Error) {
	tokens.audience.Store(upstream.AudienceOf(ctx))

	return "a-token", nil
}

// Renew implements upstream.Grants.
func (tokens *tokens) Renew(ctx context.Context, user, server, _ string) (string, humane.Error) {
	return tokens.Token(ctx, user, server)
}

// The rules are asked before a person's request goes to a server. What
// they say about the audience reaches whoever gets the token, and a
// refusal keeps the request from the server altogether.
func TestRoute(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name         string
		route        upstream.Router
		wantAudience string
		wantRefused  bool
	}{
		{name: "no rules"},
		{name: "a rule without an audience", route: func(context.Context, string, string) (string, humane.Error) { return "", nil }},
		{name: "a rule names the audience", wantAudience: "api://deploy", route: func(_ context.Context, user, server string) (string, humane.Error) {
			if user != "mock:eva" || server != "wiki" {
				return "", humane.New("The rules were asked about somebody else.", "Check the test.")
			}

			return "api://deploy", nil
		}},
		{name: "the rules refuse", wantRefused: true, route: func(context.Context, string, string) (string, humane.Error) {
			return "", humane.New("The rule and the server disagree.", "Tell an administrator.")
		}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var requests atomic.Int64

			fake := mock.NewModern()
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				requests.Add(1)
				fake.ServeHTTP(writer, request)
			}))
			t.Cleanup(server.Close)

			grants := &tokens{}
			grants.audience.Store("")

			options := []upstream.Option{upstream.WithGrants(grants)}
			if tc.route != nil {
				options = append(options, upstream.WithRoute(tc.route))
			}

			sent := call("eva", 1, "echo", `{"text":"hello"}`)
			sent.Modern = true

			answer, sendErr := upstream.New("wiki", server.URL, dial.NewClient(dial.WithPrivate(true)), options...).Send(t.Context(), sent)
			if answer != nil {
				_ = answer.Body.Close()
			}

			if tc.wantRefused {
				if sendErr == nil || requests.Load() != 0 {
					t.Fatalf("Send() = %v after %d requests, want a refusal before any", sendErr, requests.Load())
				}

				return
			}

			if sendErr != nil || requests.Load() == 0 {
				t.Fatalf("Send() = %v after %d requests", sendErr, requests.Load())
			}

			if got := grants.audience.Load(); got != tc.wantAudience {
				t.Errorf("the token was asked for the audience %q, want %q", got, tc.wantAudience)
			}
		})
	}
}
