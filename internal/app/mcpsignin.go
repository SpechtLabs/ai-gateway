package app

import (
	"context"
	"maps"
	"net/http"
	"slices"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spechtlabs/go-otel-utils/otelzap"
	"go.uber.org/zap"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/adminapi"
	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/envelope/keyring"
	rules "github.com/spechtlabs/ai-gateway/pkg/guard/policy"
	"github.com/spechtlabs/ai-gateway/pkg/identity/session"
	"github.com/spechtlabs/ai-gateway/pkg/lifecycle"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/access"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/catalog"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/connect"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/dial"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/exchange"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/grant"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/oauth"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/portal"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/signer"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/stop"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/vault"
	"github.com/spechtlabs/ai-gateway/pkg/state"
	"github.com/spechtlabs/ai-gateway/pkg/state/redis"
	"github.com/spechtlabs/ai-gateway/pkg/store"
)

// signIns are the parts that keep people's sign-ins at MCP servers. The
// replicas use them to call as a person, the dashboard to connect one.
type signIns struct {
	sealer  *vault.Sealer
	keeper  *grant.Keeper
	clients map[string]*oauth.Client

	// signed and exchanged tell a server who calls where nobody signs in
	// there: with a token of the gateway's, or one an authorization
	// server gives for the person's. Nil without such a server.
	signed    *signer.Signer
	exchanged *exchange.Exchanger
}

// newSignIns builds them for the servers with `auth: user`. Without such a
// server there are none, and no key is read.
func (connections *connections) newSignIns(ctx context.Context, settings *config.Config, entries secretState, version string) (*signIns, humane.Error) {
	found := &signIns{clients: map[string]*oauth.Client{}}

	if tellErr := connections.tell(ctx, settings, entries, found); tellErr != nil {
		return nil, tellErr
	}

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

	found.keeper = grant.New(entries, found.sealer, refreshers, grant.WithClients(entered), grant.WithChanged(announced(entries)))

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
func (connections *connections) adminParts(ctx context.Context, settings *config.Config, shared *redis.Store, manager *session.Manager, signals *signals, audit store.Writer, approvals store.Tools, stops stop.Stored, engine *rules.Engine) (*adminPieces, humane.Error) {
	signIn := http.NewServeMux()
	manager.Register(signIn)

	stored, storedErr := connections.contentStore(ctx, settings)
	if storedErr != nil {
		return nil, storedErr
	}

	personal, personalErr := connections.newSignIns(ctx, settings, shared, connections.version)
	if personalErr != nil {
		return nil, personalErr
	}

	tools, callback, toolsErr := connections.toolServers(settings, personal, shared, manager, signals, audit, engine)
	if toolsErr != nil {
		return nil, toolsErr
	}

	review, reviewErr := connections.toolReview(settings, personal, shared, approvals)
	if reviewErr != nil {
		return nil, reviewErr
	}

	if personal.signed != nil {
		// The dashboard signs too, when somebody looks at a server's
		// tools, and the replicas hand its key out with theirs.
		go lifecycle.Loop(ctx, "publish the signing key", signer.PublishEvery, signals.Logger, personal.signed.Publish)
	}

	// The consent pages of MCP servers send the browser back below /auth/.
	callback(signIn)

	options := append([]adminapi.Option{adminapi.WithContentStore(stored), tools}, connections.toolControl(ctx, settings, personal, shared, stops, signals)...)

	return &adminPieces{signIn: signIn, options: options, review: review, sealer: personal.sealer, logger: signals.Logger}, nil
}

// recordConnect writes a sign-in at an MCP server to the audit log. The
// person is the actor: nobody connects for somebody else.
func recordConnect(audit store.Writer, logger *otelzap.Logger) func(ctx context.Context, entry v1alpha1.AuditEntry) {
	return func(ctx context.Context, entry v1alpha1.AuditEntry) {
		// The browser is on its way back and the sign-in is stored. A log
		// that can't be written is said where an operator reads.
		if recordErr := audit.Record(context.WithoutCancel(ctx), entry); recordErr != nil {
			logger.Ctx(ctx).Error("the audit log has no entry for a sign-in at an MCP server", zap.String("server", entry.Target), zap.Error(recordErr))
		}
	}
}

// adminPieces is what adminParts builds.
type adminPieces struct {
	signIn  *http.ServeMux
	options []adminapi.Option

	// review is nil where no server has pinned tools.
	review *catalog.Reviewer

	// sealer is nil where nobody signs in to an MCP server.
	sealer *vault.Sealer
	logger *otelzap.Logger
}

// resealInterval is how often the vault is looked through for entries an
// older key seals. A rotation is rare, and a pass reads every entry.
const resealInterval = time.Hour

// rotate keeps the vault sealed with the active key, so that an older key
// can leave the configuration. Several replicas may do it at once: an
// entry is written only if nobody changed it in between.
func (pieces *adminPieces) rotate(ctx context.Context, entries state.Vault, stored store.Vaults) {
	if pieces.sealer == nil {
		return
	}

	rotator, logger := vault.NewRotator(pieces.sealer, entries, stored), pieces.logger

	go lifecycle.Loop(ctx, "seal the MCP sign-ins with the active key", resealInterval, logger, func(ctx context.Context) humane.Error {
		done, rotateErr := rotator.Rotate(ctx)
		if rotateErr != nil {
			return humane.Wrap(rotateErr, "The stored MCP sign-ins could not be sealed with the active key.",
				"The next pass tries again. Keep the older keys in `mcp.vault.keys` until one succeeds.")
		}

		if done.Sealed > 0 || done.Unreadable > 0 {
			logger.Ctx(ctx).Info("sealed MCP sign-ins with the active key",
				zap.Int("sealed", done.Sealed), zap.Int("unreadable", done.Unreadable), zap.Any("entriesByKey", done.Keys))
		}

		return nil
	})
}

// toolServers builds what the dashboard shows and does about MCP servers:
// the API for the list, and the address a server's consent page sends the
// browser back to.
func (connections *connections) toolServers(settings *config.Config, personal *signIns, shared *redis.Store, manager *session.Manager, signals *signals, audit store.Writer, engine *rules.Engine) (adminapi.Option, func(mux *http.ServeMux), humane.Error) {
	nothing := func(*http.ServeMux) {}

	if len(settings.MCP.Servers) == 0 {
		return adminapi.WithToolServers(nil), nothing, nil
	}

	servers, limits := make([]portal.Server, 0, len(settings.MCP.Servers)), settings.MCP.CallLimits()
	for _, key := range slices.Sorted(maps.Keys(settings.MCP.Servers)) {
		server := settings.MCP.Servers[key]
		servers = append(servers, portal.Server{
			Key: key, Title: server.Title, Description: server.Description, Personal: server.Auth == config.MCPAuthUser, CallsPerMinute: limits[key],
		})
	}

	policy := access.New(settings.MCP, engine)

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

	handler := connect.NewHandler(flow, who, connect.WithPrefix(settings.PathPrefix()), connect.WithLogger(signals.Logger),
		connect.WithRecord(recordConnect(audit, signals.Logger)))

	return adminapi.WithToolServers(portal.New(servers, policy, settings.GatewayURL(), portal.WithKeeper(personal.keeper), portal.WithStarter(flow))), handler.Register, nil
}
