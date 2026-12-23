package bedrock_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	sdk "github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/smithy-go/eventstream"

	"github.com/spechtlabs/ai-gateway/pkg/credential"
	"github.com/spechtlabs/ai-gateway/pkg/credential/aws"
	"github.com/spechtlabs/ai-gateway/pkg/guard/retention"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/provider"
	"github.com/spechtlabs/ai-gateway/pkg/provider/bedrock"
)

type keys struct{}

func (keys) Retrieve(context.Context) (sdk.Credentials, error) {
	return sdk.Credentials{AccessKeyID: "AKIDEXAMPLE", SecretAccessKey: "secret"}, nil
}

func logins(service string) credential.Login {
	return aws.NewLocal("us-east-1", "", aws.WithProvider(keys{})).Login(service, "us-east-1")
}

func newClient(t *testing.T, handler http.HandlerFunc) *bedrock.Client {
	t.Helper()

	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	return bedrock.New("us-east-1", logins, bedrock.WithRuntimeURL(server.URL+"/runtime"), bedrock.WithMantleURL(server.URL+"/mantle"))
}

func TestRoutes(t *testing.T) {
	t.Parallel()

	const (
		claude  = "global.anthropic.claude-opus-5-5"
		gpt     = "global.openai.gpt-6.1-sol"
		minimax = "minimax.minimax-m2.5"
	)

	cases := []struct {
		name, want, service, model string
		call                       provider.Call
	}{
		{name: "claude", call: provider.Call{Format: protocol.FormatMessages, ModelID: claude}, want: "/runtime/anthropic/v1/messages", service: "bedrock", model: claude},
		{
			name: "claude on mantle", call: provider.Call{Format: protocol.FormatMessages, ModelID: "anthropic.claude-opus-5-5", Endpoint: "mantle"},
			want: "/mantle/anthropic/v1/messages", service: "bedrock-mantle", model: "anthropic.claude-opus-5-5",
		},
		{
			name: "count tokens", call: provider.Call{Format: protocol.FormatMessages, ModelID: claude, Operation: protocol.OperationCountTokens},
			want: "/mantle/anthropic/v1/messages/count_tokens", service: "bedrock-mantle", model: "anthropic.claude-opus-5-5",
		},
		{name: "responses", call: provider.Call{Format: protocol.FormatResponses, ModelID: gpt}, want: "/runtime/openai/v1/responses", service: "bedrock", model: gpt},
		{name: "chat", call: provider.Call{Format: protocol.FormatChat, ModelID: minimax}, want: "/runtime/openai/v1/chat/completions", service: "bedrock", model: minimax},
		{
			name: "gpt on mantle", call: provider.Call{Format: protocol.FormatResponses, ModelID: "openai.gpt-6.1-sol", Endpoint: "mantle"},
			want: "/mantle/openai/v1/responses", service: "bedrock-mantle", model: "openai.gpt-6.1-sol",
		},
		{
			name: "others on mantle", call: provider.Call{Format: protocol.FormatChat, ModelID: minimax, Endpoint: "mantle"},
			want: "/mantle/v1/chat/completions", service: "bedrock-mantle", model: minimax,
		},
		{name: "compact", call: provider.Call{Format: protocol.FormatResponses, Operation: protocol.OperationCompact}},
		{name: "decisions", call: provider.Call{Format: protocol.FormatSystemOne}},
		{name: "unknown endpoint", call: provider.Call{Format: protocol.FormatChat, Endpoint: "elsewhere"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var (
				path, authorization string
				body                struct{ Model string }
			)

			client := newClient(t, func(_ http.ResponseWriter, request *http.Request) {
				path, authorization = request.URL.Path, request.Header.Get("Authorization")
				_ = json.NewDecoder(request.Body).Decode(&body)
			})

			tc.call.Body = []byte(`{"model":"` + tc.call.ModelID + `"}`)
			tc.call.Header = http.Header{"Authorization": {"Bearer users-token"}}

			response, callErr := client.Call(t.Context(), tc.call)
			if tc.want == "" {
				if callErr == nil || path != "" {
					t.Errorf("the call reached %q", path)
				}

				return
			}

			if callErr != nil {
				t.Fatal(callErr.Display())
			}

			_ = response.Body.Close()

			if path != tc.want || body.Model != tc.model || !strings.Contains(authorization, "/us-east-1/"+tc.service+"/aws4_request") {
				t.Errorf("got %s with model %s, signed as %s", path, body.Model, authorization)
			}
		})
	}
}

// frame encodes one message the way AWS does.
func frame(t *testing.T, writer io.Writer, kind, name, payload string) {
	t.Helper()

	message := eventstream.Message{Payload: []byte(payload)}
	message.Headers.Set(eventstream.MessageTypeHeader, eventstream.StringValue(kind))

	if kind == eventstream.ExceptionMessageType {
		message.Headers.Set(eventstream.ExceptionTypeHeader, eventstream.StringValue(name))
	} else {
		message.Headers.Set(eventstream.EventTypeHeader, eventstream.StringValue(name))
	}

	if encodeErr := eventstream.NewEncoder().Encode(writer, message); encodeErr != nil {
		t.Error(encodeErr)
	}
}

func chunk(t *testing.T, event string) string {
	t.Helper()

	payload, jsonErr := json.Marshal(map[string][]byte{"bytes": []byte(event)})
	if jsonErr != nil {
		t.Fatal(jsonErr)
	}

	return string(payload)
}

func TestEventStream(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name, want string
		format     protocol.Format
		damaged    bool
		write      func(io.Writer)
	}{
		{
			name: "messages", format: protocol.FormatMessages,
			write: func(writer io.Writer) {
				frame(t, writer, eventstream.EventMessageType, "chunk", chunk(t, `{"type":"message_start"}`))
				frame(t, writer, eventstream.EventMessageType, "chunk", chunk(t, `{"type":"message_stop"}`))
			},
			want: "event: message_start\ndata: {\"type\":\"message_start\"}\n\nevent: message_stop\ndata: {\"type\":\"message_stop\"}\n\n",
		},
		{
			name: "chat", format: protocol.FormatChat,
			write: func(writer io.Writer) {
				frame(t, writer, eventstream.EventMessageType, "chunk", chunk(t, `{"id":"1"}`))
			},
			want: "data: {\"id\":\"1\"}\n\n",
		},
		{
			name: "exception", format: protocol.FormatMessages,
			write: func(writer io.Writer) {
				frame(t, writer, eventstream.ExceptionMessageType, "throttlingException", `{"message":"secret-text"}`)
			},
			want: "event: error\ndata: {\"error\":{\"message\":\"Bedrock ended the stream: throttlingException\",\"type\":\"rate_limit_error\"},\"type\":\"error\"}\n\n",
		},
		{
			name: "exception for Codex", format: protocol.FormatResponses,
			write: func(writer io.Writer) {
				frame(t, writer, eventstream.ExceptionMessageType, "modelStreamErrorException", `{"message":"secret-text"}`)
			},
			want: "event: error\ndata: {\"code\":\"server_error\",\"message\":\"Bedrock ended the stream: modelStreamErrorException\",\"param\":null,\"type\":\"error\"}\n\n",
		},
		{
			name: "exception in Chat Completions", format: protocol.FormatChat,
			write: func(writer io.Writer) {
				frame(t, writer, eventstream.ExceptionMessageType, "throttlingException", `{"message":"secret-text"}`)
			},
			want: "data: {\"error\":{\"code\":\"rate_limit_exceeded\",\"message\":\"Bedrock ended the stream: throttlingException\",\"param\":null,\"type\":\"rate_limit_exceeded\"}}\n\n",
		},
		{name: "damaged", damaged: true, write: func(writer io.Writer) { _, _ = writer.Write([]byte(strings.Repeat("x", 64))) }},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			client := newClient(t, func(writer http.ResponseWriter, _ *http.Request) {
				writer.Header().Set("Content-Type", "application/vnd.amazon.eventstream")
				tc.write(writer)
			})

			response, callErr := client.Call(t.Context(), provider.Call{Format: tc.format, Body: []byte(`{}`), Stream: true})
			if callErr != nil {
				t.Fatal(callErr.Display())
			}
			defer func() { _ = response.Body.Close() }()

			body, readErr := io.ReadAll(response.Body)
			if string(body) != tc.want || (readErr != nil) != tc.damaged || response.Header.Get("Content-Type") != "text/event-stream" {
				t.Errorf("got %q, error %v, type %s", body, readErr, response.Header.Get("Content-Type"))
			}
		})
	}
}

func TestProver(t *testing.T) {
	t.Parallel()

	const (
		none    = `{"mode":"none","updatedAt":"2026-12-01T00:00:00Z"}`
		enabled = `{"programId":"openai-zdr","status":"enabled","optIn":"enabled"}`
	)

	cases := []struct {
		name, runtime, mantle, logging, program string
		openAI                                  bool
		want                                    retention.Level
	}{
		{name: "nothing kept", runtime: none, mantle: none, logging: `{}`, want: retention.LevelNone},
		{name: "aws reviews", runtime: `{"mode":"aws_review"}`, mantle: none, logging: `{}`, want: retention.LevelStandard},
		{name: "mantle keeps", runtime: none, mantle: `{"mode":"default"}`, logging: `{}`, want: retention.LevelStandard},
		{name: "no mode", runtime: `{}`, mantle: none, logging: `{}`, want: retention.LevelStandard},
		{name: "logging", runtime: none, mantle: none, logging: `{"loggingConfig":{"textDataDeliveryEnabled":true}}`, want: retention.LevelStandard},
		{name: "logging denied", runtime: none, mantle: none},
		{name: "gpt", runtime: none, mantle: none, logging: `{}`, program: enabled, openAI: true, want: retention.LevelNone},
		{name: "gpt not enrolled", runtime: none, mantle: none, logging: `{}`, program: `{"status":"eligible"}`, openAI: true, want: retention.LevelStandard},
		{name: "gpt unknown", runtime: none, mantle: none, logging: `{}`, openAI: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			answers := map[string]string{
				"/control/data-retention": tc.runtime, "/mantle/v1/data_retention": tc.mantle,
				"/control/logging/modelinvocations": tc.logging, "/control/trusted-access-programs/openai-zdr": tc.program,
			}

			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				service := "/bedrock/"
				if strings.HasPrefix(request.URL.Path, "/mantle") {
					service = "/bedrock-mantle/"
				}

				if answers[request.URL.Path] == "" || !strings.Contains(request.Header.Get("Authorization"), service) {
					writer.WriteHeader(http.StatusForbidden)

					return
				}

				_, _ = io.WriteString(writer, answers[request.URL.Path])
			}))
			t.Cleanup(server.Close)

			options := []bedrock.Option{bedrock.WithControlURL(server.URL + "/control"), bedrock.WithMantleURL(server.URL + "/mantle")}
			if tc.openAI {
				options = append(options, bedrock.WithOpenAI())
			}

			level, source, proveErr := bedrock.NewProver("us-east-1", logins, options...).Prove(t.Context())
			if level != tc.want || (proveErr == nil) != (tc.want != "") {
				t.Errorf("level = %q (%s), error = %v", level, source, proveErr)
			}
		})
	}
}

// An expired session is renewed once, without the client noticing.
func TestExpiredSession(t *testing.T) {
	t.Parallel()

	calls := 0
	client := newClient(t, func(writer http.ResponseWriter, _ *http.Request) {
		if calls++; calls == 1 {
			writer.Header().Set("X-Amzn-Errortype", "ExpiredTokenException")
			writer.WriteHeader(http.StatusForbidden)
		}
	})

	response, callErr := client.Call(t.Context(), provider.Call{Format: protocol.FormatChat, Body: []byte(`{}`)})
	if callErr != nil {
		t.Fatal(callErr.Display())
	}

	_ = response.Body.Close()

	if response.Status != http.StatusOK || calls != 2 {
		t.Errorf("status %d after %d calls", response.Status, calls)
	}
}

// The current SDKs send a version of Anthropic's API that the older Claude
// models on Bedrock refuse.
func TestOlderClaudeGetsTheOldVersion(t *testing.T) {
	t.Parallel()

	cases := []struct {
		model string
		want  string
	}{
		{model: "global.anthropic.claude-opus-5-5", want: "2026-10-21"},
		{model: "global.anthropic.claude-fable-5-2", want: "2026-10-21"},
		{model: "us.anthropic.claude-opus-4-8", want: "2026-10-21"},
		{model: "us.anthropic.claude-opus-4-7", want: "2026-10-21"},
		{model: "us.anthropic.claude-sonnet-4-6", want: "2023-06-01"},
		{model: "us.anthropic.claude-haiku-4-5-20251001-v1:0", want: "2023-06-01"},
		{model: "anthropic.claude-sonnet-4-20250514-v1:0", want: "2023-06-01"},
		{model: "anthropic.claude-3-5-sonnet-20241022-v2:0", want: "2023-06-01"},
		{model: "arn:aws:bedrock:us-east-1:111122223333:application-inference-profile/abc", want: "2026-10-21"},
	}

	for _, tc := range cases {
		t.Run(tc.model, func(t *testing.T) {
			t.Parallel()

			var version string

			client := newClient(t, func(_ http.ResponseWriter, request *http.Request) { version = request.Header.Get("Anthropic-Version") })

			response, callErr := client.Call(t.Context(), provider.Call{
				Format: protocol.FormatMessages, ModelID: tc.model, Body: []byte(`{}`), Header: http.Header{"Anthropic-Version": {"2026-10-21"}},
			})
			if callErr != nil {
				t.Fatal(callErr.Display())
			}

			_ = response.Body.Close()

			if version != tc.want {
				t.Errorf("version = %q, want %q", version, tc.want)
			}
		})
	}
}

// Tokens are counted at mantle, which names the models without their date
// and reads the betas from the header.
func TestCountingFitsMantle(t *testing.T) {
	t.Parallel()

	var (
		betas string
		body  []byte
	)

	client := newClient(t, func(_ http.ResponseWriter, request *http.Request) {
		betas = request.Header.Get("Anthropic-Beta")
		body, _ = io.ReadAll(request.Body)
	})

	response, callErr := client.Call(t.Context(), provider.Call{
		Format: protocol.FormatMessages, Operation: protocol.OperationCountTokens, ModelID: "us.anthropic.claude-haiku-4-5-20251001-v1:0",
		Body: []byte(`{"model":"us.anthropic.claude-haiku-4-5-20251001-v1:0","messages":[],"anthropic_beta":["context-1m-2025-08-07","bad name"]}`),
	})
	if callErr != nil {
		t.Fatal(callErr.Display())
	}

	_ = response.Body.Close()

	if want := `{"model":"anthropic.claude-haiku-4-5","messages":[]}`; string(body) != want || betas != "context-1m-2025-08-07" {
		t.Errorf("mantle got %s with the betas %q, want %s with one beta", body, betas, want)
	}
}
