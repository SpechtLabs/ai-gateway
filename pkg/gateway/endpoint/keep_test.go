package endpoint_test

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/envelope/keyring"
	"github.com/spechtlabs/ai-gateway/pkg/envelope/locker"
	"github.com/spechtlabs/ai-gateway/pkg/gateway/endpoint"
	"github.com/spechtlabs/ai-gateway/pkg/gateway/keep"
	"github.com/spechtlabs/ai-gateway/pkg/guard/retention"
	statemocks "github.com/spechtlabs/ai-gateway/pkg/state/mocks"
)

// TestKeptContent checks which requests hand their content to the workers,
// and that it is the request, what the provider got and the answer.
func TestKeptContent(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name, who, path, model string
		status                 int
		wantStatus             int
		wantKept               bool
	}{
		{name: "a request is kept with its answer", who: "engineer", path: "/v1/messages", model: "opus", status: 200, wantStatus: 200, wantKept: true},
		{name: "a failed request is kept too", who: "engineer", path: "/v1/messages", model: "opus", status: 400, wantStatus: 400, wantKept: true},
		// The rule says that nobody stores it, and the gateway is somebody.
		{name: "a model under zero data retention is never kept", who: "engineer", path: "/v1/messages", model: "fable", status: 200, wantStatus: 200},
		{name: "a refused request is never kept", who: "other", path: "/v1/messages", model: "fable", status: 200, wantStatus: 403},
		{name: "counting tokens is never kept", who: "engineer", path: "/v1/messages/count_tokens", model: "opus", status: 200, wantStatus: 200},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			answer := messagesAnswer
			if tc.path != "/v1/messages" {
				answer = `{"input_tokens":12}`
			}

			contents := &statemocks.Contents{}
			sealing := locker.New(keyring.New("test", []keyring.Key{{ID: "test", Secret: bytes.Repeat([]byte{7}, keyring.KeySize)}}))
			keeper := keep.New(contents, sealing, config.ContentFull, 4096)
			gateway := newGateway(t, respond(tc.status, "application/json", answer), endpoint.WithKeeper(keeper))
			gateway.prove(retention.LevelNone)

			body := prompt(tc.model, "")
			request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, tc.path, strings.NewReader(body))
			request.Header.Set("Authorization", "Bearer "+tc.who+"-"+tokenMarker)
			request.Header.Set("User-Agent", "a-program/1.0")

			recorder := httptest.NewRecorder()
			gateway.handler.ServeHTTP(recorder, request)

			if recorder.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d: %s", recorder.Code, tc.wantStatus, recorder.Body.String())
			}

			// The content is handed over after the handler has returned.
			keeper.Wait(t.Context())

			waiting, _ := contents.Waiting(t.Context(), 10)
			if !tc.wantKept {
				if len(waiting) != 0 {
					t.Errorf("content was kept: %+v", waiting)
				}

				return
			}

			if len(waiting) != 1 {
				t.Fatalf("%d contents were kept, want 1", len(waiting))
			}

			content, openErr := sealing.Open(waiting[0].Content)
			if openErr != nil || waiting[0].Content.Sealed == "" {
				t.Fatalf("Open() = %v of %+v, want sealed content that opens", openErr, waiting[0].Content)
			}

			if content.RequestID != recorder.Header().Get("X-Aigw-Request-Id") || content.RequestID == "" || content.User != "test:eva" || content.StartedAt.IsZero() {
				t.Errorf("content = %+v, want the ID of the answer, the user and the time", content)
			}

			if content.Sent.Text != body || content.Sent.Format != "messages" {
				t.Errorf("sent = %+v, want the request as it came", content.Sent)
			}

			headers := content.Sent.Headers
			if headers["User-Agent"] == nil || headers["Authorization"] != nil {
				t.Errorf("headers = %v, want the program and no token", headers)
			}

			// The provider knows the model under its own name.
			if content.Forwarded == nil || !strings.Contains(content.Forwarded.Text, "vendor/opus") || !strings.Contains(content.Forwarded.Text, promptMarker) {
				t.Errorf("forwarded = %+v, want the request as the provider got it", content.Forwarded)
			}

			if content.Answer == nil || content.Answer.Text != recorder.Body.String() {
				t.Errorf("answer = %+v, want what the client got: %s", content.Answer, recorder.Body.String())
			}
		})
	}
}
