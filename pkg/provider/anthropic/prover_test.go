package anthropic_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/credential"
	"github.com/spechtlabs/ai-gateway/pkg/credential/static"
	"github.com/spechtlabs/ai-gateway/pkg/guard/retention"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/provider"
	"github.com/spechtlabs/ai-gateway/pkg/provider/anthropic"
)

func TestProver(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name, answer string
		want         retention.Level
	}{
		{name: "none", answer: `{"id":"wrkspc_1","inference_data_privacy":{"safeguards_storage":{"type":"none"}}}`, want: retention.LevelNone},
		{name: "internal", answer: `{"id":"wrkspc_1","inference_data_privacy":{"safeguards_storage":{"type":"internal"}}}`, want: retention.LevelStandard},
		{name: "external", answer: `{"id":"wrkspc_1","inference_data_privacy":{"safeguards_storage":{"type":"external"}}}`, want: retention.LevelStandard},
		{name: "not enabled", answer: `{"id":"wrkspc_1"}`, want: retention.LevelStandard},
		{name: "other workspace", answer: `{"id":"wrkspc_2","inference_data_privacy":{"safeguards_storage":{"type":"none"}}}`},
		{name: "refused"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				if tc.answer == "" || request.URL.Path != "/v1/organizations/workspaces/wrkspc_1" || request.Header.Get("Anthropic-Beta") != "efs-2026-10-01" {
					writer.WriteHeader(http.StatusForbidden)
				}

				_, _ = io.WriteString(writer, tc.answer)
			}))
			t.Cleanup(server.Close)

			login := credential.NewBearer(static.New("env://KEY", func(string) (string, bool) { return "admin", true }))

			level, source, proveErr := anthropic.NewProver(server.URL, "wrkspc_1", login).Prove(t.Context())
			if level != tc.want || (proveErr == nil) != (tc.want != "") {
				t.Errorf("level = %q (%s), error = %v", level, source, proveErr)
			}
		})
	}
}

func TestFederated(t *testing.T) {
	t.Parallel()

	var got *http.Request

	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, request *http.Request) { got = request }))
	t.Cleanup(server.Close)

	client := anthropic.NewFederated(static.New("env://KEY", func(string) (string, bool) { return "short-lived", true }), anthropic.WithBaseURL(server.URL))

	response, callErr := client.Call(t.Context(), provider.Call{Operation: protocol.OperationCountTokens})
	if callErr != nil {
		t.Fatal(callErr.Display())
	}

	_ = response.Body.Close()

	if got.URL.Path != "/v1/messages/count_tokens" || got.Header.Get("Authorization") != "Bearer short-lived" || got.Header.Get("X-Api-Key") != "" {
		t.Errorf("got %s with %v", got.URL, got.Header)
	}

	if _, callErr := client.Call(t.Context(), provider.Call{Format: protocol.FormatChat}); callErr == nil { //nolint:bodyclose // There is none.
		t.Error("Anthropic got a chat completion")
	}
}
