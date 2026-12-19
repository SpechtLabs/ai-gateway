package connect

import (
	"context"
	"net/http"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/credential"
	"github.com/spechtlabs/ai-gateway/pkg/credential/aws"
	"github.com/spechtlabs/ai-gateway/pkg/credential/azure"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/provider"
	"github.com/spechtlabs/ai-gateway/pkg/provider/transport"
)

// scopeManagement is the scope of Azure's management API.
// https://learn.microsoft.com/en-us/rest/api/azure/
const scopeManagement = "https://management.azure.com/.default"

// AWS returns the login for a service with a role.
func (connector *Connector) AWS(service, region, role string) credential.Login {
	return connector.aws(region, role).Login(service, region)
}

func (connector *Connector) aws(region, role string) *aws.Keys {
	if connector.development || role == "" {
		return aws.NewLocal(region, "")
	}

	return aws.NewRole(region, role, connector.account.IdentityToken(aws.Audience))
}

// Azure returns the login for Azure's management API.
func (connector *Connector) Azure(upstream config.Upstream) credential.Login {
	return credential.NewBearer(connector.azure(upstream).Token(scopeManagement))
}

func (connector *Connector) azure(upstream config.Upstream) *azure.App {
	if connector.development || upstream.ClientID == "" {
		return azure.NewLocal(upstream.TenantID)
	}

	return azure.NewFederated(upstream.TenantID, upstream.ClientID, connector.account.IdentityToken(azure.Audience))
}

// anyFormat calls the mock, which has the paths of the original APIs.
type anyFormat struct {
	base   string
	client *transport.Client
}

// Call implements provider.Provider.
func (mock anyFormat) Call(ctx context.Context, call provider.Call) (*provider.Response, humane.Error) {
	path := map[protocol.Format]string{
		protocol.FormatMessages: "/v1/messages", protocol.FormatResponses: "/v1/responses",
		protocol.FormatChat: "/v1/chat/completions", protocol.FormatSystemOne: "/v1/systemone",
	}[call.Format]

	switch call.Operation {
	case protocol.OperationCountTokens:
		path += "/count_tokens"
	case protocol.OperationCompact:
		path += "/compact"
	case protocol.OperationGenerate:
	}

	if path == "" {
		return nil, transport.Unsupported(call)
	}

	return mock.client.Send(ctx, transport.Request{URL: mock.base + path, Header: transport.Pick(call.Header, "Anthropic-Version", "Anthropic-Beta"), Body: call.Body, Login: noLogin{}})
}

// noLogin sends a fixed key, because the mock checks that there is one.
type noLogin struct{}

// Apply implements credential.Login.
func (noLogin) Apply(_ context.Context, request *http.Request, _ []byte) humane.Error {
	request.Header.Set("X-Api-Key", "mock")

	return nil
}

// Renew implements credential.Login.
func (noLogin) Renew(*http.Request, int, http.Header) bool { return false }
