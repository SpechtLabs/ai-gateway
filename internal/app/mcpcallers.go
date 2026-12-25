package app

import (
	"cmp"
	"context"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/change"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/exchange"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/signer"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// secretState is the shared state the sign-ins at MCP servers use: the
// sealed tokens of people, the public keys of the replicas, and the news
// that somebody's tools changed.
type secretState interface {
	state.Vault
	state.Keyring
	state.Feed
}

// announced tells the replicas that a person's sign-in at a server
// changed, so that a client with an open stream asks for its tools
// again. It is a hint: if it fails, the client asks when its list ends.
func announced(feed state.Feed) func(ctx context.Context, user, server string) {
	announcer := change.NewAnnouncer(feed)

	return func(ctx context.Context, user, server string) {
		_ = announcer.Tools(ctx, user, server)
	}
}

// tell builds what tells a server who calls without a sign-in of the
// person there: the signer for the servers with `auth: signed`, with its
// key made and published, and the exchanger for those with `auth:
// exchange`. Without such servers there is neither.
func (connections *connections) tell(ctx context.Context, settings *config.Config, keys state.Keyring, found *signIns) humane.Error {
	signed, exchanged := map[string]signer.Server{}, map[string]exchange.Server{}

	for key, server := range settings.MCP.Servers {
		switch server.Auth {
		case config.MCPAuthSigned:
			signed[key] = signer.Server{Audience: cmp.Or(server.Signed.Audience, server.URL), Groups: server.Signed.Groups}
		case config.MCPAuthExchange:
			target, targetErr := connections.exchangeOf(key, server.Exchange)
			if targetErr != nil {
				return targetErr
			}

			exchanged[key] = target
		}
	}

	if len(exchanged) > 0 {
		found.exchanged = exchange.New(exchanged)
	}

	if len(signed) == 0 {
		return nil
	}

	found.signed = signer.New(settings.GatewayURL(), keys, signed)

	return found.signed.MakeKey(ctx)
}

// exchangeOf reads how one server's tokens are exchanged.
func (connections *connections) exchangeOf(key string, configured config.MCPExchange) (exchange.Server, humane.Error) {
	target := exchange.Server{
		TokenURL: configured.TokenURL, OnBehalfOf: configured.Flow == config.MCPFlowOnBehalfOf, ClientID: configured.ClientID,
		Scope: configured.Scope, Audience: configured.Audience, Resource: configured.Resource,
	}

	for field, reference := range map[string]string{"clientAssertion": configured.ClientAssertion, "clientSecret": configured.ClientSecret} {
		if reference == "" {
			continue
		}

		source, sourceErr := connections.secrets.Source(reference)
		if sourceErr != nil {
			return exchange.Server{}, humane.Wrap(sourceErr, "The gateway's proof for the authorization server of the MCP server "+key+" can't be used.",
				"Check `mcp.servers."+key+".exchange."+field+"`.")
		}

		if field == "clientAssertion" {
			target.Assertion = source
		} else {
			target.Secret = source
		}
	}

	return target, nil
}
