package app

import (
	"maps"
	"slices"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/identity"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/access"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/dial"
	mcpendpoint "github.com/spechtlabs/ai-gateway/pkg/mcp/endpoint"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/upstream"
)

// mcp builds the MCP endpoints, or nothing without a server.
func (serving *serving) mcp(verifier identity.Verifier) (*mcpendpoint.Handler, humane.Error) {
	settings := serving.settings
	if len(settings.MCP.Servers) == 0 {
		return nil, nil //nolint:nilnil // no servers is a valid configuration, not a failure
	}

	// Two clients, so that the check of the address is a property of the
	// connection and not a decision per request.
	public, private := dial.NewClient(), dial.NewClient(dial.WithPrivate(true))
	servers := make(map[string]mcpendpoint.Server, len(settings.MCP.Servers))

	for _, key := range slices.Sorted(maps.Keys(settings.MCP.Servers)) {
		server := settings.MCP.Servers[key]
		options := []upstream.Option{upstream.WithTimeout(server.Timeout), upstream.WithVersion(serving.version)}

		if server.Auth == config.MCPAuthService {
			source, sourceErr := serving.connections.secrets.Source(server.Credential)
			if sourceErr != nil {
				return nil, humane.Wrap(sourceErr, "The credential of the MCP server "+key+" can't be used.", "Check `mcp.servers."+key+".credential`.")
			}

			options = append(options, upstream.WithCredential(source, server.Header))
		}

		doer := public
		if server.Private || settings.Development {
			doer = private
		}

		servers[key] = mcpendpoint.Server{Client: upstream.New(key, server.URL, doer, options...), Title: server.Title}
	}

	return mcpendpoint.New(verifier, servers, access.New(settings.MCP), serving.signals.Logger,
		mcpendpoint.WithBlocked(serving.watcher.Blocked), mcpendpoint.WithPublicURL(settings.Server.PublicURL), mcpendpoint.WithVersion(serving.version)), nil
}
