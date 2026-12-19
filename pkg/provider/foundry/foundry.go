// Package foundry calls models on Microsoft Foundry.
//
//	foundry.go  the Client and its addresses
//	prover.go   asks what a resource keeps
//
// The body names the deployment instead of the model. A deployment can have
// any name, so the API is chosen by the format of the call, never by the
// name.
package foundry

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

// Each API has its own scope, even though two are the same today, so that
// their tokens are never mixed up when Microsoft changes one.
const (
	// ScopeClaude is for Claude.
	// https://platform.claude.com/docs/en/build-with-claude/claude-in-microsoft-foundry
	ScopeClaude = "https://ai.azure.com/.default"

	// ScopeOpenAI is for Responses and Chat Completions. Older samples use
	// the scope of Cognitive Services.
	// https://learn.microsoft.com/en-us/azure/foundry/foundry-models/concepts/endpoints
	ScopeOpenAI = "https://ai.azure.com/.default"

	// ScopeDecision is for System One.
	// https://learn.microsoft.com/en-us/azure/foundry/foundry-models/how-to/use-foundry-models-microsoft-decision
	ScopeDecision = "https://cognitiveservices.azure.com/.default"
)

const (
	// anthropicPrefix is in front of Anthropic's paths. Counting tokens is
	// supported: https://platform.claude.com/docs/en/build-with-claude/token-counting
	anthropicPrefix = "/anthropic"

	// https://learn.microsoft.com/en-us/azure/foundry/openai/how-to/responses
	responsesPath = "/openai/v1/responses"
	compactPath   = "/openai/v1/responses/compact"

	// https://learn.microsoft.com/en-us/azure/foundry/foundry-models/concepts/endpoints
	chatPath = "/openai/v1/chat/completions"

	// https://learn.microsoft.com/en-us/azure/foundry/foundry-models/how-to/use-foundry-models-microsoft-decision
	systemOnePath = "/providers/microsoft/v1/systemone"
)

// Logins returns the login for a scope.
type Logins func(scope string) credential.Login

// KeyLogin logs in with a key of the resource instead of an Entra token.
func KeyLogin(key credential.Source) credential.Login {
	return credential.NewHeader(key, "Api-Key")
}

// Client calls one resource.
type Client struct {
	baseURL   string
	claude    credential.Login
	openAI    credential.Login
	decision  credential.Login
	transport *transport.Client
}

var _ provider.Provider = (*Client)(nil)

type options struct {
	baseURL  string
	settings transport.Settings
}

// Option configures a Client.
type Option func(*options)

// WithBaseURL replaces the resource's public address.
func WithBaseURL(baseURL string) Option {
	return func(options *options) {
		if baseURL != "" {
			options.baseURL = strings.TrimSuffix(baseURL, "/")
		}
	}
}

// WithSettings sets the timeouts.
func WithSettings(settings transport.Settings) Option {
	return func(options *options) { options.settings = settings }
}

// New returns a client for the resource with this name.
func New(resource string, logins Logins, with ...Option) *Client {
	chosen := &options{baseURL: fmt.Sprintf("https://%s.services.ai.azure.com", resource)}
	for _, option := range with {
		option(chosen)
	}

	return &Client{
		baseURL: chosen.baseURL, claude: logins(ScopeClaude), openAI: logins(ScopeOpenAI), decision: logins(ScopeDecision),
		transport: transport.New(chosen.settings, "Request-Id", "X-Request-Id", "Apim-Request-Id"),
	}
}

// Call implements provider.Provider.
func (client *Client) Call(ctx context.Context, call provider.Call) (*provider.Response, humane.Error) {
	path, header, login, routeErr := client.route(call)
	if routeErr != nil {
		return nil, routeErr
	}

	return client.transport.Send(ctx, transport.Request{URL: client.baseURL + path, Header: header, Body: call.Body, Login: login})
}

func (client *Client) route(call provider.Call) (string, http.Header, credential.Login, humane.Error) {
	generates := call.Operation == protocol.OperationGenerate || call.Operation == ""

	switch {
	case call.Format == protocol.FormatMessages, call.Format == "":
		path, pathErr := anthropic.Path(call)

		return anthropicPrefix + path, anthropic.Header(call.Header), client.claude, pathErr
	case call.Format == protocol.FormatResponses && generates:
		return responsesPath, nil, client.openAI, nil
	case call.Format == protocol.FormatResponses && call.Operation == protocol.OperationCompact:
		return compactPath, nil, client.openAI, nil
	case call.Format == protocol.FormatChat && generates:
		return chatPath, nil, client.openAI, nil
	case call.Format == protocol.FormatSystemOne && generates:
		return systemOnePath, nil, client.decision, nil
	default:
		return "", nil, nil, transport.Unsupported(call)
	}
}
