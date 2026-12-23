package app

import (
	"context"
	"maps"
	"net/http"
	"slices"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/adminapi"
	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/envelope/keyring"
	"github.com/spechtlabs/ai-gateway/pkg/identity/session"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/access"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/connect"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/dial"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/grant"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/oauth"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/portal"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/vault"
	"github.com/spechtlabs/ai-gateway/pkg/state"
	"github.com/spechtlabs/ai-gateway/pkg/state/redis"
)

// signIns are the parts that keep people's sign-ins at MCP servers. The
// replicas use them to call as a person, the dashboard to connect one.
type signIns struct {
	sealer  *vault.Sealer
	keeper  *grant.Keeper
	clients map[string]*oauth.Client
}

// newSignIns builds them for the servers with `auth: user`. Without such a
// server there are none, and no key is read.
func (connections *connections) newSignIns(ctx context.Context, settings *config.Config, entries state.Vault, version string) (*signIns, humane.Error) {
	found := &signIns{clients: map[string]*oauth.Client{}}

	// As for the MCP servers themselves: whether an address inside the
	// network may be reached is a property of the connection.
	public, private := dial.NewClient(), dial.NewClient(dial.WithPrivate(true))

	for key, server := range settings.MCP.Servers {
		if server.Auth != config.MCPAuthUser {
			continue
		}

		doer := public
		if server.Private || settings.Development {
			doer = private
		}

		found.clients[key] = oauth.New(doer, oauth.WithVersion(version), oauth.WithPlainHTTP(settings.Development))
	}

	if len(found.clients) == 0 {
		return found, nil
	}

	keys, keysErr := connections.newKeys(ctx, settings.MCP.Vault, "mcp.vault.keys")
	if keysErr != nil {
		return nil, keysErr
	}

	found.sealer = vault.New(keyring.New(settings.MCP.Vault.Active, keys))
	if checkErr := found.sealer.Check(); checkErr != nil {
		return nil, checkErr
	}

	refreshers, entered := make(map[string]grant.Refresher, len(found.clients)), make(map[string]grant.Client, len(found.clients))

	for _, key := range slices.Sorted(maps.Keys(found.clients)) {
		refreshers[key] = found.clients[key]

		client, clientErr := connections.enteredClient(key, settings.MCP.Servers[key].OAuth)
		if clientErr != nil {
			return nil, clientErr
		}

		entered[key] = client
	}

	found.keeper = grant.New(entries, found.sealer, refreshers, grant.WithClients(entered))

	return found, nil
}

// enteredClient returns the client an administrator entered for a server,
// which is empty where the gateway registers itself.
func (connections *connections) enteredClient(key string, configured config.MCPOAuth) (grant.Client, humane.Error) {
	client := grant.Client{ID: configured.ClientID}
	if configured.ClientSecret == "" {
		return client, nil
	}

	source, sourceErr := connections.secrets.Source(configured.ClientSecret)
	if sourceErr != nil {
		return grant.Client{}, humane.Wrap(sourceErr, "The client secret for the MCP server "+key+" can't be used.", "Check `mcp.servers."+key+".oauth.clientSecret`.")
	}

	client.Secret = source.Token

	return client, nil
}

// flow returns what connects a person, for the dashboard.
func (connections *connections) flow(settings *config.Config, personal *signIns, values connect.Values, entries state.Vault) (*connect.Flow, humane.Error) {
	servers := make(map[string]connect.Server, len(personal.clients))

	for _, key := range slices.Sorted(maps.Keys(personal.clients)) {
		configured := settings.MCP.Servers[key]
		client, clientErr := connections.enteredClient(key, configured.OAuth)
		if clientErr != nil {
			return nil, clientErr
		}

		server := connect.Server{
			URL: configured.URL, Authority: personal.clients[key], ClientID: client.ID, Secret: client.Secret, Scopes: configured.OAuth.Scopes,
			MetadataURL: configured.OAuth.MetadataURL, Resource: configured.OAuth.Resource,
		}

		servers[key] = server
	}

	return connect.New(values, entries, personal.sealer, personal.keeper, servers, settings.DashboardURL()), nil
}

// adminParts builds the parts of the dashboard that need a secret: the
// routes that sign people in, the stored content and the MCP servers.
func (connections *connections) adminParts(ctx context.Context, settings *config.Config, shared *redis.Store, manager *session.Manager, signals *signals, version string) (*http.ServeMux, []adminapi.Option, humane.Error) {
	signIn := http.NewServeMux()
	manager.Register(signIn)

	stored, storedErr := connections.contentStore(ctx, settings)
	if storedErr != nil {
		return nil, nil, storedErr
	}

	tools, callback, toolsErr := connections.toolServers(ctx, settings, shared, manager, signals, version)
	if toolsErr != nil {
		return nil, nil, toolsErr
	}

	// The consent pages of MCP servers send the browser back below /auth/.
	callback(signIn)

	return signIn, []adminapi.Option{adminapi.WithContentStore(stored), tools}, nil
}

// toolServers builds what the dashboard shows and does about MCP servers:
// the API for the list, and the address a server's consent page sends the
// browser back to.
func (connections *connections) toolServers(ctx context.Context, settings *config.Config, shared *redis.Store, manager *session.Manager, signals *signals, version string) (adminapi.Option, func(mux *http.ServeMux), humane.Error) {
	nothing := func(*http.ServeMux) {}

	if len(settings.MCP.Servers) == 0 {
		return adminapi.WithToolServers(nil), nothing, nil
	}

	personal, personalErr := connections.newSignIns(ctx, settings, shared, version)
	if personalErr != nil {
		return nil, nil, personalErr
	}

	servers := make([]portal.Server, 0, len(settings.MCP.Servers))
	for _, key := range slices.Sorted(maps.Keys(settings.MCP.Servers)) {
		server := settings.MCP.Servers[key]
		servers = append(servers, portal.Server{Key: key, Title: server.Title, Description: server.Description, Personal: server.Auth == config.MCPAuthUser})
	}

	policy := access.New(settings.MCP)

	if personal.keeper == nil {
		return adminapi.WithToolServers(portal.New(servers, policy, settings.GatewayURL())), nothing, nil
	}

	flow, flowErr := connections.flow(settings, personal, shared, shared)
	if flowErr != nil {
		return nil, nil, flowErr
	}

	who := func(request *http.Request) (string, bool) {
		caller, callerErr := manager.Authenticate(request)

		return caller.ID, callerErr == nil
	}

	handler := connect.NewHandler(flow, who, settings.PathPrefix(), signals.Logger)

	return adminapi.WithToolServers(portal.New(servers, policy, settings.GatewayURL(), portal.WithKeeper(personal.keeper), portal.WithStarter(flow))), handler.Register, nil
}
