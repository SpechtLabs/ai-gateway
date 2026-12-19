// Package vercel calls the Vercel AI Gateway.
//
//	vercel.go  the Client
//	body.go    demands zero data retention inside a request
//	prover.go  which models can never be covered
package vercel

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/credential"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/provider"
	"github.com/spechtlabs/ai-gateway/pkg/provider/anthropic"
	"github.com/spechtlabs/ai-gateway/pkg/provider/transport"
)

const (
	// BaseURL is the gateway's public address.
	// https://vercel.com/docs/ai-gateway/sdks-and-apis
	BaseURL = "https://ai-gateway.vercel.sh"

	// https://vercel.com/docs/ai-gateway/sdks-and-apis/responses
	responsesPath = "/v1/responses"

	// https://vercel.com/docs/ai-gateway/sdks-and-apis/responses/compaction
	compactPath = "/v1/responses/compact"

	// https://vercel.com/docs/ai-gateway/sdks-and-apis/openai-chat-completions
	chatPath = "/v1/chat/completions"
)

// Client calls the gateway of one team.
type Client struct {
	baseURL   string
	login     credential.Login
	transport *transport.Client
}

var _ provider.Provider = (*Client)(nil)

type options struct {
	baseURL  string
	settings transport.Settings
}

// Option configures a Client.
type Option func(*options)

// WithBaseURL replaces the public address.
func WithBaseURL(baseURL string) Option {
	return func(options *options) { options.baseURL = strings.TrimSuffix(baseURL, "/") }
}

// WithSettings sets the timeouts.
func WithSettings(settings transport.Settings) Option {
	return func(options *options) { options.settings = settings }
}

// New returns a client. Vercel knows static API keys only.
func New(credentials credential.Source, with ...Option) *Client {
	chosen := &options{baseURL: BaseURL}
	for _, option := range with {
		option(chosen)
	}

	return &Client{
		baseURL: chosen.baseURL, login: credential.NewBearer(credentials),
		transport: transport.New(chosen.settings, "Request-Id", "X-Request-Id", "X-Vercel-Id"),
	}
}

// Call implements provider.Provider.
func (client *Client) Call(ctx context.Context, call provider.Call) (*provider.Response, humane.Error) {
	path, header, routeErr := route(call)
	if routeErr != nil {
		return nil, routeErr
	}

	if call.ZeroRetention {
		if refusal := checkZeroRetention(call); refusal != nil {
			return nil, refusal
		}
	}

	body, steerErr := steer(call.Body, call.ZeroRetention)
	if steerErr != nil {
		return nil, humane.Wrap(steerErr, "The routing options for Vercel can't be checked, so the request wasn't sent.", "Remove `providerOptions` from the request.")
	}

	return client.transport.Send(ctx, transport.Request{URL: client.baseURL + path, Header: header, Body: body, Login: client.login})
}

func route(call provider.Call) (string, http.Header, humane.Error) {
	generates := call.Operation == protocol.OperationGenerate || call.Operation == ""

	switch {
	case call.Format == protocol.FormatMessages, call.Format == "":
		path, pathErr := anthropic.Path(call)

		return path, anthropic.Header(call.Header), pathErr
	case call.Format == protocol.FormatResponses && generates:
		return responsesPath, nil, nil
	case call.Format == protocol.FormatResponses && call.Operation == protocol.OperationCompact:
		return compactPath, nil, nil
	case call.Format == protocol.FormatChat && generates:
		return chatPath, nil, nil
	default:
		return "", nil, transport.Unsupported(call)
	}
}

// checkZeroRetention refuses what Vercel would answer while data is kept, or
// where its documentation doesn't say that the demand has an effect.
func checkZeroRetention(call provider.Call) humane.Error {
	const advice = "Route the model to an upstream with proven zero data retention."

	if AlwaysRetained(call.ModelID) {
		return humane.New(fmt.Sprintf("Every provider behind Vercel keeps the data of %q, so the request wasn't sent.", call.ModelID), advice)
	}

	if call.Operation != protocol.OperationGenerate && call.Operation != "" {
		return humane.New(fmt.Sprintf("Vercel doesn't document zero data retention for %q, so the request wasn't sent.", call.Operation), advice)
	}

	return nil
}
