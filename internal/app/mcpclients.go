package app

import (
	"cmp"
	"context"
	"maps"
	"net/http"
	"slices"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/adminapi"
	"github.com/spechtlabs/ai-gateway/pkg/config"
	rules "github.com/spechtlabs/ai-gateway/pkg/guard/policy"
	"github.com/spechtlabs/ai-gateway/pkg/identity"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/access"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/dial"
	mcpendpoint "github.com/spechtlabs/ai-gateway/pkg/mcp/endpoint"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/issuer"
	"github.com/spechtlabs/ai-gateway/pkg/state"
	"github.com/spechtlabs/ai-gateway/pkg/store"
)

// sessionLifetime is how long a sign-in at the web UI lasts. Without SCIM
// a program's access lasts as long and no longer: the gateway learns only
// at a sign-in that somebody left or changed groups.
const sessionLifetime = 12 * time.Hour

// letClientsSignIn gives programs that sign in with OAuth their routes
// below /auth/, where the sign-in of people is too.
func (pieces *adminPieces) letClientsSignIn(clients *issuer.Handler, option adminapi.Option) {
	if clients != nil {
		clients.Register(pieces.signIn)
	}

	pieces.options = append(pieces.options, option)
}

// start runs what the admin role does in the background for MCP: it
// seals sign-ins with the current key, and looks at what servers offer.
func (pieces *adminPieces) start(ctx context.Context, entries state.Vault, stored store.Vaults) {
	pieces.rotate(ctx, entries, stored)
	pieces.watchTools(ctx)
}

// clientKeep is how long a person's yes to a program lasts.
func clientKeep(settings *config.Config) time.Duration {
	if settings.SCIM.Enabled() {
		return cmp.Or(settings.MCP.Clients.Keep, issuer.DefaultKeep)
	}

	return cmp.Or(settings.MCP.Clients.Keep, sessionLifetime)
}

// clientFeatures says which optional parts of the sign-in are on.
func clientFeatures(settings *config.Config) issuer.Features {
	return issuer.Features{Documents: settings.MCP.Clients.UsesDocuments(), Registration: settings.MCP.Clients.Registration.Enabled}
}

// clientSignIn lets a replica accept the tokens of programs that signed
// in with OAuth, or does nothing where that is off.
func (serving *serving) clientSignIn(apply func(principal identity.Principal) (identity.Principal, humane.Error)) mcpendpoint.Option {
	settings := serving.settings
	if !settings.MCP.Clients.SignIn {
		return func(*mcpendpoint.Handler) {}
	}

	return mcpendpoint.WithSignIn(issuer.NewChecker(serving.values, time.Now), apply, settings.GatewayURL(), settings.DashboardURL(), clientFeatures(settings))
}

// unfollowed is an HTTP client that reads what an address answers and
// never what it points to: the document of one address must not speak
// for another.
func unfollowed(client *http.Client) *http.Client {
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	return client
}

// clientIssuer builds the authorization server for programs, with its
// routes below /auth/ and what the web UI needs of it. It returns nothing
// where the sign-in is off.
func (connections *connections) clientIssuer(settings *config.Config, values issuer.Values, grants issuer.Grants, known provisioned, blocked func() map[string]string, signals *signals, audit store.Writer, engine *rules.Engine) (*issuer.Handler, adminapi.Option) {
	if !settings.MCP.Clients.SignIn {
		return nil, func(*adminapi.Handler) {}
	}

	entered := make([]issuer.Client, 0, len(settings.MCP.Clients.Known))
	for _, client := range settings.MCP.Clients.Known {
		entered = append(entered, issuer.Client{ID: client.ID, Name: client.Name, Redirects: client.Redirects})
	}

	options := []issuer.ClientsOption{issuer.WithRegistered(grants)}

	if settings.MCP.Clients.UsesDocuments() {
		// The address of a document comes from whoever sends a request,
		// so the gateway only fetches it from the internet.
		options = append(options, issuer.WithDocuments(unfollowed(dial.NewClient(dial.WithPrivate(settings.Development)))),
			issuer.WithInsecureDocuments(settings.Development))
	}

	policy, keys, keep := access.New(settings.MCP, engine), slices.Sorted(maps.Keys(settings.MCP.Servers)), clientKeep(settings)

	serverOptions := []issuer.Option{
		issuer.WithKeep(keep), issuer.WithDirectory(known.apply), issuer.WithAccess(policy.Allows), issuer.WithBlocked(blocked),
		issuer.WithRecord(recordConnect(audit, signals.Logger)),
	}

	if settings.MCP.Clients.Registration.Enabled {
		serverOptions = append(serverOptions, issuer.WithRegistration(settings.MCP.Clients.Registration.Redirects))
	}

	server := issuer.New(settings.GatewayURL(), keys, issuer.NewClients(entered, options...), values, grants, serverOptions...)

	titles := make(map[string]string, len(keys))
	for _, key := range keys {
		titles[key] = cmp.Or(settings.MCP.Servers[key].Title, key)
	}

	consent := settings.DashboardURL() + "/ui/authorize"

	return issuer.NewHandler(server, consent, signals.Logger), adminapi.WithClientSignIn(server, titles, keep)
}
