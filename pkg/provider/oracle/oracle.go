// Package oracle calls models on Oracle Cloud's Generative AI service through
// its OpenAI-compatible API.
package oracle

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/credential"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/provider"
	"github.com/spechtlabs/ai-gateway/pkg/provider/transport"
)

const (
	// https://docs.oracle.com/en-us/iaas/Content/generative-ai/responses-api.htm
	basePath      = "/openai/v1"
	responsesPath = "/responses"
	compactPath   = "/responses/compact"

	// https://docs.oracle.com/en-us/iaas/Content/generative-ai/chat-completions-api.htm
	chatPath = "/chat/completions"

	// headerCompartment and headerOPCCompartment are what Oracle's own
	// library sends. The documentation doesn't mention them.
	// https://github.com/oracle-samples/oci-openai
	headerCompartment    = "CompartmentId"
	headerOPCCompartment = "Opc-Compartment-Id"

	// headerProject is how OpenAI's SDK sends its `project`, which Oracle's
	// documentation says is required.
	headerProject = "OpenAI-Project"
)

// Client calls one region.
type Client struct {
	baseURL     string
	compartment string
	project     string
	login       credential.Login
	transport   *transport.Client
}

var _ provider.Provider = (*Client)(nil)

type options struct {
	baseURL  string
	project  string
	settings transport.Settings
}

// Option configures a Client.
type Option func(*options)

// WithBaseURL replaces the region's public address.
func WithBaseURL(baseURL string) Option {
	return func(options *options) {
		if baseURL != "" {
			options.baseURL = strings.TrimSuffix(baseURL, "/")
		}
	}
}

// WithProject sets the OCID of the Generative AI project.
func WithProject(project string) Option {
	return func(options *options) { options.project = project }
}

// WithSettings sets the timeouts.
func WithSettings(settings transport.Settings) Option {
	return func(options *options) { options.settings = settings }
}

// New returns a client. The login is a signature, or a bearer token with an
// API key of the Generative AI service.
func New(region, compartment string, login credential.Login, with ...Option) *Client {
	chosen := &options{baseURL: fmt.Sprintf("https://inference.generativeai.%s.oci.oraclecloud.com", region)}
	for _, option := range with {
		option(chosen)
	}

	return &Client{
		baseURL: chosen.baseURL, compartment: compartment, project: chosen.project, login: login,
		transport: transport.New(chosen.settings, "X-Request-Id", "Opc-Request-Id"),
	}
}

// Call implements provider.Provider.
func (client *Client) Call(ctx context.Context, call provider.Call) (*provider.Response, humane.Error) {
	path, pathErr := route(call)
	if pathErr != nil {
		return nil, pathErr
	}

	header := http.Header{}

	for name, value := range map[string]string{headerCompartment: client.compartment, headerOPCCompartment: client.compartment, headerProject: client.project} {
		if value != "" {
			header.Set(name, value)
		}
	}

	return client.transport.Send(ctx, transport.Request{URL: client.baseURL + basePath + path, Header: header, Body: call.Body, Login: client.login})
}

func route(call provider.Call) (string, humane.Error) {
	generates := call.Operation == protocol.OperationGenerate || call.Operation == ""

	switch {
	case call.Format == protocol.FormatResponses && generates:
		return responsesPath, nil
	case call.Format == protocol.FormatResponses && call.Operation == protocol.OperationCompact:
		return compactPath, nil
	case call.Format == protocol.FormatChat && generates:
		return chatPath, nil
	default:
		return "", transport.Unsupported(call)
	}
}
