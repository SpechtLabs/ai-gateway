package foundry_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/credential"
	"github.com/spechtlabs/ai-gateway/pkg/guard/retention"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/provider"
	"github.com/spechtlabs/ai-gateway/pkg/provider/foundry"
)

type token string

func (token token) Token(context.Context) (string, humane.Error) { return string(token), nil }

func TestRoutes(t *testing.T) {
	t.Parallel()

	cases := []struct {
		format      protocol.Format
		operation   protocol.Operation
		path, scope string
		version     bool
	}{
		{format: protocol.FormatMessages, path: "/anthropic/v1/messages", scope: foundry.ScopeClaude, version: true},
		{format: protocol.FormatMessages, operation: protocol.OperationCountTokens, path: "/anthropic/v1/messages/count_tokens", scope: foundry.ScopeClaude, version: true},
		{format: protocol.FormatResponses, operation: protocol.OperationGenerate, path: "/openai/v1/responses", scope: foundry.ScopeOpenAI},
		{format: protocol.FormatResponses, operation: protocol.OperationCompact, path: "/openai/v1/responses/compact", scope: foundry.ScopeOpenAI},
		{format: protocol.FormatChat, path: "/openai/v1/chat/completions", scope: foundry.ScopeOpenAI},
		{format: protocol.FormatSystemOne, path: "/providers/microsoft/v1/systemone", scope: foundry.ScopeDecision},
		{format: protocol.FormatSystemOne, operation: protocol.OperationCompact},
	}

	for _, tc := range cases {
		var got *http.Request

		server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, request *http.Request) { got = request }))

		client := foundry.New("resource", func(scope string) credential.Login { return credential.NewBearer(token(scope)) }, foundry.WithBaseURL(server.URL))

		response, callErr := client.Call(t.Context(), provider.Call{
			Format: tc.format, Operation: tc.operation, ModelID: "any-name", Body: []byte(`{}`), Header: http.Header{"Api-Key": {"users-key"}, "Cookie": {"c"}},
		})
		if callErr == nil {
			_ = response.Body.Close()
		}

		server.Close()

		if tc.path == "" {
			if callErr == nil || got != nil {
				t.Errorf("%s %s was sent", tc.format, tc.operation)
			}

			continue
		}

		if callErr != nil || got.URL.Path != tc.path || got.Header.Get("Authorization") != "Bearer "+tc.scope ||
			(got.Header.Get("Anthropic-Version") != "") != tc.version || got.Header.Get("Api-Key") != "" || got.Header.Get("Cookie") != "" {
			t.Errorf("%s %s: got %s with %v, error %v", tc.format, tc.operation, got.URL, got.Header, callErr)
		}
	}
}

func TestProver(t *testing.T) {
	t.Parallel()

	const (
		base = "/subscriptions/sub/resourceGroups/group/providers/Microsoft.CognitiveServices/accounts/resource"
		off  = `{"properties":{"capabilities":[{"name":"VirtualNetworks"},{"name":"ContentLogging","value":"false"}]}}`
		gpt  = `{"name":"a","properties":{"model":{"format":"OpenAI","name":"gpt-6.1-sol"}}}`
		opus = `{"name":"b","properties":{"model":{"format":"Anthropic","name":"claude-opus-5-5"}}}`
	)

	cases := []struct {
		name, account, first, second string
		want                         retention.Level
	}{
		{name: "off", account: off, first: gpt, want: retention.LevelNone},
		{name: "absent", account: `{"properties":{"capabilities":[{"name":"VirtualNetworks"}]}}`, first: gpt, want: retention.LevelStandard},
		{name: "on", account: strings.Replace(off, `"false"`, `"true"`, 1), first: gpt, want: retention.LevelStandard},
		{name: "claude next to GPT", account: off, first: gpt + "," + opus, want: retention.LevelStandard},
		{name: "claude on the second page", account: off, first: gpt, second: opus, want: retention.LevelStandard},
		{name: "no access to deployments", account: off},
		{name: "no access"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var address string

			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				answer := ""

				switch {
				case request.URL.Query().Get("api-version") != "2024-10-01" || request.Header.Get("Authorization") != "Bearer management":
				case request.URL.Path == base:
					answer = tc.account
				case request.URL.Query().Get("page") == "2":
					answer = `{"value":[` + tc.second + `]}`
				case request.URL.Path == base+"/deployments" && tc.second != "":
					answer = `{"value":[` + tc.first + `],"nextLink":"` + address + base + `/deployments?api-version=2024-10-01&page=2"}`
				case request.URL.Path == base+"/deployments" && tc.first != "":
					answer = `{"value":[` + tc.first + `]}`
				}

				if answer == "" {
					writer.WriteHeader(http.StatusForbidden)
				}

				_, _ = io.WriteString(writer, answer)
			}))
			t.Cleanup(server.Close)

			address = server.URL

			level, source, proveErr := foundry.NewProver(foundry.Account{ManagementURL: server.URL, Subscription: "sub", ResourceGroup: "group", Resource: "resource"},
				credential.NewBearer(token("management"))).Prove(t.Context())
			if level != tc.want || (proveErr == nil) != (tc.want != "") {
				t.Errorf("level = %q (%s), error = %v", level, source, proveErr)
			}
		})
	}
}
