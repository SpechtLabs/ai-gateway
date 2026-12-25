package grant

import (
	"cmp"
	"context"
	"slices"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/mcp/oauth"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/vault"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// Connection is what a person may know about their sign-in at a server.
// It holds no secret.
type Connection struct {
	// Server is the key of the MCP server.
	Server string

	// Lost is true if the server no longer accepts the sign-in.
	Lost bool

	// Scopes are what was granted.
	Scopes []string

	// ConnectedAt is when the person gave their consent, and RenewedAt
	// when the gateway last got new tokens.
	ConnectedAt time.Time
	RenewedAt   time.Time
}

// Connections returns the sign-ins of a person, sorted by server.
func (keeper *Keeper) Connections(ctx context.Context, user string) ([]Connection, humane.Error) {
	entries, readErr := keeper.entries.VaultedOf(ctx, user)
	if readErr != nil {
		return nil, readErr
	}

	found := make([]Connection, 0, len(entries))

	for _, entry := range entries {
		found = append(found, Connection{
			Server: entry.Server, Lost: entry.State == state.GrantLost, Scopes: entry.Scopes,
			ConnectedAt: entry.ConnectedAt, RenewedAt: entry.UpdatedAt,
		})
	}

	slices.SortFunc(found, func(left, right Connection) int { return cmp.Compare(left.Server, right.Server) })

	return found, nil
}

// Save stores what a person's consent gave, in place of what was there.
func (keeper *Keeper) Save(ctx context.Context, user, server, issuer string, granted oauth.Grant, asked []string) humane.Error {
	now := keeper.clock()
	entry := state.Vaulted{
		Kind: state.KindGrant, User: user, Server: server, Issuer: issuer, Scopes: granted.Scopes,
		State: state.GrantConnected, ConnectedAt: now, UpdatedAt: now, ExpiresAt: granted.ExpiresAt,
	}

	// Many servers only say what they granted when it differs from what
	// was asked.
	if len(entry.Scopes) == 0 {
		entry.Scopes = asked
	}

	sealed, sealErr := keeper.sealer.Seal(entry, vault.Tokens{Access: granted.Access, Refresh: granted.Refresh})
	if sealErr != nil {
		return sealErr
	}

	// A refresh may change the entry between the read and the write. The
	// consent is newer than anything a refresh gives, so it tries again.
	for range 5 {
		before, _, readErr := keeper.entries.Vaulted(ctx, state.KindGrant, user, server)
		if readErr != nil {
			return readErr
		}

		written, writeErr := keeper.entries.Vault(ctx, sealed, before.Version)
		if writeErr == nil && written {
			keeper.tell(ctx, user, server)
		}

		if writeErr != nil || written {
			return writeErr
		}
	}

	return humane.New("The sign-in at the MCP server "+server+" could not be stored, because it kept changing.", "Try again.")
}

// Disconnect removes a person's sign-in and tells the server's
// authorization server, if it listens. It reports whether the server was
// told: without that, the consent still stands at the server, and only the
// gateway has forgotten the tokens.
func (keeper *Keeper) Disconnect(ctx context.Context, user, server string) (bool, humane.Error) {
	entry, found, readErr := keeper.entries.Vaulted(ctx, state.KindGrant, user, server)
	if readErr != nil || !found {
		return false, readErr
	}

	// Revoking comes first and may fail. The tokens go either way.
	revoked := keeper.revoke(ctx, entry)

	if dropErr := keeper.entries.Drop(ctx, state.KindGrant, user, server, keeper.clock()); dropErr != nil {
		return revoked, dropErr
	}

	keeper.tell(ctx, user, server)

	return revoked, nil
}

func (keeper *Keeper) revoke(ctx context.Context, entry state.Vaulted) bool {
	var tokens vault.Tokens
	if openErr := keeper.sealer.Open(entry, &tokens); openErr != nil {
		return false
	}

	refresher, registration, setupErr := keeper.registration(ctx, entry.Server)
	if setupErr != nil {
		return false
	}

	// The refresh token takes the access tokens with it at servers that
	// follow RFC 7009. Without one the access token is all there is.
	revoked, revokeErr := refresher.Revoke(ctx, registration, cmp.Or(tokens.Refresh, tokens.Access))

	return revoked && revokeErr == nil
}
