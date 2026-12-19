// Package anthropic calls Anthropic's Messages API.
//
//	anthropic.go  the Client
//	prover.go     asks what the workspace keeps
package anthropic

import (
	"context"
	"net/http"
	"strings"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/credential"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/provider"
	"github.com/spechtlabs/ai-gateway/pkg/provider/transport"
)

const (
	// BaseURL is Anthropic's public address.
	// https://platform.claude.com/docs/en/api/overview
	BaseURL = "https://api.anthropic.com"

	// VercelBaseURL is the Vercel AI Gateway's public address. Use package
	// vercel for new code, which also speaks the other formats.
	VercelBaseURL = "https://ai-gateway.vercel.sh"

	// MessagesPath and CountTokensPath are the same at every provider that
	// offers the Messages API, below a prefix of its own.
	MessagesPath = "/v1/messages"

	// CountTokensPath only counts.
	CountTokensPath = "/v1/messages/count_tokens" //nolint:gosec // An address, not a secret.

	// defaultVersion is sent for clients that don't name one.
	defaultVersion = "2023-06-01"
)

// Client calls one upstream.
type Client struct {
	baseURL   string
	login     credential.Login
	settings  transport.Settings
	transport *transport.Client
}

var _ provider.Provider = (*Client)(nil)

// Option configures a Client.
type Option func(*Client)

// WithBaseURL replaces Anthropic's public address.
func WithBaseURL(baseURL string) Option {
	return func(client *Client) { client.baseURL = strings.TrimSuffix(baseURL, "/") }
}

// WithLogin replaces the API key, for example with the bearer token of a
// federated login.
func WithLogin(login credential.Login) Option {
	return func(client *Client) { client.login = login }
}

// WithFirstByteTimeout bounds the wait for the headers.
func WithFirstByteTimeout(timeout time.Duration) Option {
	return func(client *Client) { client.settings.FirstByteTimeout = timeout }
}

// WithIdleTimeout bounds the silence within a response.
func WithIdleTimeout(timeout time.Duration) Option {
	return func(client *Client) { client.settings.IdleTimeout = timeout }
}

// New returns a client that logs in with an API key. Zero timeouts become the
// defaults.
func New(credentials credential.Source, options ...Option) *Client {
	client := &Client{baseURL: BaseURL, login: credential.NewHeader(credentials, "X-Api-Key")}
	for _, option := range options {
		option(client)
	}

	client.transport = transport.New(client.settings, "Request-Id")

	return client
}

// NewFederated returns a client that sends the credentials as a bearer token,
// which is what Anthropic's workload identity federation hands out.
// https://platform.claude.com/docs/en/manage-claude/workload-identity-federation
func NewFederated(credentials credential.Source, options ...Option) *Client {
	return New(credentials, append([]Option{WithLogin(credential.NewBearer(credentials))}, options...)...)
}

// Call implements provider.Provider.
func (client *Client) Call(ctx context.Context, call provider.Call) (*provider.Response, humane.Error) {
	path, pathErr := Path(call)
	if pathErr != nil {
		return nil, pathErr
	}

	return client.transport.Send(ctx, transport.Request{URL: client.baseURL + path, Header: Header(call.Header), Body: call.Body, Login: client.login})
}

// Path returns the address of an operation of the Messages API. A call
// without a format means Messages.
func Path(call provider.Call) (string, humane.Error) {
	if call.Format != protocol.FormatMessages && call.Format != "" {
		return "", transport.Unsupported(call)
	}

	switch call.Operation {
	case protocol.OperationGenerate, "":
		return MessagesPath, nil
	case protocol.OperationCountTokens:
		return CountTokensPath, nil
	default:
		return "", transport.Unsupported(call)
	}
}

// Header copies only headers with a known meaning. Everything else from the
// client stays here, its token above all.
func Header(from http.Header) http.Header {
	picked := transport.Pick(from, "Anthropic-Version", "Anthropic-Beta")
	if picked.Get("Anthropic-Version") == "" {
		picked.Set("Anthropic-Version", defaultVersion)
	}

	return picked
}
