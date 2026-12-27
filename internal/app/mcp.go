package app

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/access"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/catalog"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/dial"
	mcpendpoint "github.com/spechtlabs/ai-gateway/pkg/mcp/endpoint"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/gate"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/journal"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/limit"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/registry"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/stop"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/upstream"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// mcp builds the MCP endpoints, or nothing without a server.
func (serving *serving) mcp(ctx context.Context, found *handlers) (*mcpendpoint.Handler, humane.Error) {
	settings := serving.settings
	if len(settings.MCP.Servers) == 0 {
		return nil, nil //nolint:nilnil // no servers is a valid configuration, not a failure
	}

	personal, personalErr := serving.connections.newSignIns(ctx, settings, serving.vault, serving.version)
	if personalErr != nil {
		return nil, personalErr
	}

	found.signed = personal.signed

	policy := access.New(settings.MCP, found.engine)

	clients, clientsErr := serving.connections.upstreams(settings, personal, serving.sessions, policy)
	if clientsErr != nil {
		return nil, clientsErr
	}

	servers, known := make(map[string]mcpendpoint.Server, len(clients)), make(map[string]gate.Server, len(clients))
	pinned := false

	for key, client := range clients {
		server := settings.MCP.Servers[key]
		pinned = pinned || server.PinsTools()

		servers[key] = mcpendpoint.Server{Client: client, Title: server.Title, Personal: server.Auth == config.MCPAuthUser, Pinned: server.PinsTools()}
		known[key] = gate.Server{Title: server.Title, Pinned: server.PinsTools(), Groups: policy.GroupsOf(key), Auth: cmp.Or(server.Auth, config.MCPAuthNone)}
	}

	found.registry = serving.registry(found, policy)

	book := catalog.NewBook()
	if pinned {
		// A replica that doesn't know what is approved yet would tell a
		// client that a server has no tools, and the client would keep
		// that. So it isn't ready before it knows.
		serving.watcher.Require(state.DocumentTools, func(content []byte) humane.Error {
			defer found.changed()

			return book.Load(content)
		})
	}

	// What administrators switched off. A replica that has not seen the
	// document yet stops nothing: a switch is the exception.
	stops := stop.NewBoard(time.Now)
	serving.watcher.Handle(state.DocumentStops, func(content []byte) humane.Error {
		defer found.changed()

		return stops.Load(content)
	})

	found.calls = journal.New(serving.calls, journal.WithLogger(serving.signals.Logger),
		journal.WithDropped(serving.metrics.CallDropped), journal.WithCounted(serving.metrics.ToolCall))

	options := []gate.Option{gate.WithLogger(serving.signals.Logger)}
	if settings.Secrets.Mode != config.SecretsOff {
		options = append(options, gate.WithScanner(found.scanner, settings.Secrets.Mode == config.SecretsEnforce))
	}

	return mcpendpoint.New(found.verifier, servers, policy, serving.signals.Logger,
		mcpendpoint.WithBlocked(serving.watcher.Blocked), mcpendpoint.WithPublicURL(settings.Server.PublicURL), mcpendpoint.WithDashboard(settings.DashboardURL()),
		mcpendpoint.WithVersion(serving.version), mcpendpoint.WithTracer(serving.signals.Tracer), mcpendpoint.WithCalls(found.calls), mcpendpoint.WithLimits(limit.New(serving.tally, settings.MCP.CallLimits())), mcpendpoint.WithInput(serving.mail, serving.sessions), mcpendpoint.WithStops(stops), serving.clientSignIn(found.people.apply), mcpendpoint.WithTools(gate.New(book, found.engine, known, options...))), nil
}

// registry lists the servers for clients that read an MCP registry.
func (serving *serving) registry(found *handlers, policy *access.Policy) *registry.Handler {
	settings := serving.settings.MCP
	servers := make([]registry.Server, 0, len(settings.Servers))

	for _, key := range slices.Sorted(maps.Keys(settings.Servers)) {
		server := settings.Servers[key]
		servers = append(servers, registry.Server{Key: key, Title: server.Title, Description: server.Description, Public: server.Listed == config.MCPListedPublic})
	}

	// Where a program can sign in by itself it finds out how from the
	// server's own answer, and needs no header named.
	return registry.New(serving.settings.GatewayURL(), servers, found.verifier, policy.Allows,
		registry.WithAnonymous(settings.Registry.Anonymous), registry.WithHeader(!settings.Clients.SignIn), registry.WithBlocked(serving.watcher.Blocked))
}

// upstreams builds the clients that talk to the MCP servers, by key.
// With shared, the replicas of a role use one session per client with a
// server that has sessions. With a policy, the rules about routes to MCP
// servers are asked before every request of a person.
func (connections *connections) upstreams(settings *config.Config, personal *signIns, shared state.Shared, policy *access.Policy) (map[string]*upstream.Client, humane.Error) {
	// Two clients, so that the check of the address is a property of the
	// connection and not a decision per request.
	public, private := dial.NewClient(), dial.NewClient(dial.WithPrivate(true))

	clients := make(map[string]*upstream.Client, len(settings.MCP.Servers))

	for _, key := range slices.Sorted(maps.Keys(settings.MCP.Servers)) {
		server := settings.MCP.Servers[key]
		options := []upstream.Option{upstream.WithTimeout(server.Timeout), upstream.WithVersion(connections.version)}
		if shared != nil {
			options = append(options, upstream.WithSharedSessions(shared))
		}

		if policy != nil {
			options = append(options, upstream.WithRoute(routeOf(policy)))
		}

		if server.Auth == config.MCPAuthService {
			source, sourceErr := connections.secrets.Source(server.Credential)
			if sourceErr != nil {
				return nil, humane.Wrap(sourceErr, "The credential of the MCP server "+key+" can't be used.", "Check `mcp.servers."+key+".credential`.")
			}

			options = append(options, upstream.WithCredential(source, server.Header))
		}

		if server.Transport == config.MCPTransportSSE {
			options = append(options, upstream.WithSSE())
		}

		doer := public
		if server.Private || settings.Development {
			doer = private
		}

		clients[key] = upstream.New(key, server.URL, doer, append(options, personal.grants(server.Auth)...)...)
	}

	return clients, nil
}

// grants returns where a client finds what it sends for a person, by the
// way the server is signed in to.
func (personal *signIns) grants(auth string) []upstream.Option {
	switch auth {
	case config.MCPAuthUser:
		return []upstream.Option{upstream.WithGrants(personal.keeper)}
	case config.MCPAuthSigned:
		return []upstream.Option{upstream.WithGrants(personal.signed)}
	case config.MCPAuthExchange:
		return []upstream.Option{upstream.WithGrants(personal.exchanged)}
	default:
		return nil
	}
}

// routeOf asks the rules how the gateway signs in to a server for the
// person of a request.
func routeOf(policy *access.Policy) upstream.Router {
	return func(ctx context.Context, user, server string) (string, humane.Error) {
		person := upstream.PersonOf(ctx)

		route, routeErr := policy.Route(ctx, access.UserOf(user, person.Name, person.Groups), server)

		return route.Audience, routeErr
	}
}
