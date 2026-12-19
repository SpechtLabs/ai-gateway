package vercel_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/guard/retention"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/provider"
	"github.com/spechtlabs/ai-gateway/pkg/provider/vercel"
)

type key string

func (token key) Token(context.Context) (string, humane.Error) { return string(token), nil }

// received is what reached the fake provider.
type received struct {
	path, body string
	header     http.Header
}

func call(t *testing.T, request provider.Call) (*received, humane.Error) {
	t.Helper()

	var got *received

	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, request *http.Request) {
		body, _ := io.ReadAll(request.Body)
		got = &received{path: request.URL.Path, body: string(body), header: request.Header}
	}))
	defer server.Close()

	response, callErr := vercel.New(key("upstream-key"), vercel.WithBaseURL(server.URL+"/")).Call(t.Context(), request)
	if callErr == nil {
		_ = response.Body.Close()
	}

	return got, callErr
}

func TestPaths(t *testing.T) {
	t.Parallel()

	cases := []struct {
		format    protocol.Format
		operation protocol.Operation
		want      string
	}{
		{format: protocol.FormatMessages, want: "/v1/messages"},
		{format: protocol.FormatMessages, operation: protocol.OperationCountTokens, want: "/v1/messages/count_tokens"},
		{format: protocol.FormatResponses, operation: protocol.OperationGenerate, want: "/v1/responses"},
		{format: protocol.FormatResponses, operation: protocol.OperationCompact, want: "/v1/responses/compact"},
		{format: protocol.FormatChat, want: "/v1/chat/completions"},
		{format: protocol.FormatChat, operation: protocol.OperationCompact},
		{format: protocol.FormatSystemOne},
	}

	for _, tc := range cases {
		got, callErr := call(t, provider.Call{Format: tc.format, Operation: tc.operation, Body: []byte(`{}`), Header: http.Header{"Authorization": {"Bearer users-token"}}})
		if tc.want == "" {
			if callErr == nil || got != nil {
				t.Errorf("%s %s was sent", tc.format, tc.operation)
			}

			continue
		}

		if callErr != nil || got.path != tc.want || got.header.Get("Authorization") != "Bearer upstream-key" || got.body != `{}` {
			t.Errorf("%s %s reached the provider as %+v, error %v", tc.format, tc.operation, got, callErr)
		}
	}
}

func TestZeroRetention(t *testing.T) {
	t.Parallel()

	cases := []struct{ name, body, want string }{
		{name: "no options", body: "{\"model\": \"m\",\n \"input\":1.0}", want: "{\"model\": \"m\",\n \"input\":1.0,\"providerOptions\":{\"gateway\":{\"zeroDataRetention\":true}}}"},
		{name: "empty", body: ` { } `, want: ` {"providerOptions":{"gateway":{"zeroDataRetention":true}}}`},
		{
			name: "other options", body: `{"a":1,"providerOptions": {"anthropic": {"x":[1, 2]}},"b":2}`,
			want: `{"a":1,"providerOptions": {"anthropic": {"x":[1, 2]},"gateway":{"zeroDataRetention":true}},"b":2}`,
		},
		{
			name: "turned off by the client", body: `{"providerOptions":{"gateway":{"order":["a"],"zeroDataRetention": false}}}`,
			want: `{"providerOptions":{"gateway":{"zeroDataRetention":true}}}`,
		},
		{name: "escaped name", body: `{"providerOptions":{}}`, want: `{"providerOptions":{"gateway":{"zeroDataRetention":true}}}`},
		{name: "twice", body: `{"providerOptions":{},"providerOptions":{"gateway":{"zeroDataRetention":false}}}`},
		{
			name: "twice inside", body: `{"providerOptions":{"gateway":{"zeroDataRetention":true,"zeroDataRetention":false}}}`,
			want: `{"providerOptions":{"gateway":{"zeroDataRetention":true}}}`,
		},
		{name: "not an object", body: `{"providerOptions":null}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got, callErr := call(t, provider.Call{Format: protocol.FormatChat, ModelID: "openai/gpt-6-sol", ZeroRetention: true, Body: []byte(tc.body)})
			if tc.want == "" {
				if callErr == nil || got != nil {
					t.Error("the request was sent without the demand")
				}

				return
			}

			if callErr != nil {
				t.Fatal(callErr.Display())
			}

			if got.body != tc.want || !json.Valid([]byte(got.body)) {
				t.Errorf("got  %s\nwant %s", got.body, tc.want)
			}
		})
	}
}

func TestNeverWithoutRetention(t *testing.T) {
	t.Parallel()

	cases := []provider.Call{
		{Format: protocol.FormatMessages, ModelID: "anthropic/claude-fable-5.2"},
		{Format: protocol.FormatMessages, ModelID: "anthropic/claude-mythos-5.2"},
		{Format: protocol.FormatMessages, Operation: protocol.OperationCountTokens, ModelID: "anthropic/claude-opus-5.5"},
	}

	for _, request := range cases {
		request.Body, request.ZeroRetention = []byte(`{}`), true

		if got, callErr := call(t, request); got != nil || callErr == nil || !strings.Contains(callErr.Error(), "wasn't sent") {
			t.Errorf("%s %s: sent %v, error %v", request.ModelID, request.Operation, got != nil, callErr)
		}
	}

	if vercel.AlwaysRetained("claude-opus-5-5") {
		t.Error("Opus counts as always retained")
	}

	if level, _, proveErr := vercel.NewProver().Prove(t.Context()); level != retention.LevelNone || proveErr != nil {
		t.Errorf("level %s, error %v", level, proveErr)
	}
}

// A client must not reach a model at Vercel that the gateway didn't check.
func TestClientsCannotSteer(t *testing.T) {
	t.Parallel()

	cases := []struct{ name, body, want string }{
		{name: "nothing to remove", body: `{"a": 1}`, want: `{"a": 1}`},
		{name: "fallback models", body: `{"a":1,"models":["anthropic/claude-fable-5.2"]}`, want: `{"a":1}`},
		{
			name: "gateway options", body: `{"a":1,"providerOptions":{"gateway":{"models":["anthropic/claude-fable-5.2"],"byok":{}},"openai":{"x":1}}}`,
			want: `{"a":1,"providerOptions":{"openai":{"x":1}}}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got, callErr := call(t, provider.Call{Format: protocol.FormatChat, ModelID: "openai/gpt-6-sol", Body: []byte(tc.body)})
			if callErr != nil {
				t.Fatal(callErr.Display())
			}

			if got.body != tc.want {
				t.Errorf("got  %s\nwant %s", got.body, tc.want)
			}
		})
	}
}
