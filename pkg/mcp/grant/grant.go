// Package grant keeps what MCP servers gave to people: it hands a request
// the person's token for a server, and gets the next one when the token is
// about to end.
//
// Refreshing is where gateways lose sign-ins. Most authorization servers
// replace the refresh token with every use and take the whole sign-in away
// when an old one shows up again, which is what happens when two replicas
// refresh at the same moment. So here one of them refreshes and the others
// wait for what it wrote:
//
//   - a refresh happens under a lock in Redis, per person and server,
//   - whoever gets the lock reads the stored tokens again first, because
//     the one before may just have finished,
//   - the new refresh token is stored before the new access token is used,
//     and only if nobody changed the entry in between,
//   - after an `invalid_grant` the entry is read once more before the
//     sign-in is declared lost.
package grant

import (
	"context"
	"crypto/rand"
	"errors"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/mcp/oauth"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/vault"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

const (
	// early is how long before its end a token is replaced. A call that
	// starts with less would carry a token that ends on the way.
	early = time.Minute

	// lease is how long one refresh may take before another replica tries.
	lease = 30 * time.Second

	// patience is how long a request waits for a refresh somebody else is
	// doing, and pause how often it looks.
	patience = 10 * time.Second
	pause    = 100 * time.Millisecond
)

// Refresher gets the next tokens from an authorization server.
type Refresher interface {
	// Refresh trades a refresh token for the next tokens.
	Refresh(ctx context.Context, registration vault.Registration, refresh string) (oauth.Grant, humane.Error)

	// Revoke tells the authorization server that a token is not wanted
	// any longer, and reports whether the server has a way to hear it.
	Revoke(ctx context.Context, registration vault.Registration, token string) (bool, humane.Error)
}

// Keeper hands out and renews the tokens of people. It is safe for
// concurrent use, and so are several of them on one Redis.
type Keeper struct {
	entries state.Vault
	sealer  *vault.Sealer
	servers map[string]Refresher
	clients map[string]Client
	clock   func() time.Time
	sleep   func(ctx context.Context, wait time.Duration)
	changed func(ctx context.Context, user, server string)
}

// Option changes how a keeper is built.
type Option func(*Keeper)

// Client is a client an administrator registered at a server's
// authorization server.
type Client struct {
	// ID is the client ID.
	ID string

	// Secret returns its secret, and is nil for a public client.
	Secret func(ctx context.Context) (string, humane.Error)
}

// WithClients sets the clients from the configuration, by server. One of
// them is used in place of the client the vault holds for its server, so a
// client ID or a secret that was corrected counts at once, also for the
// sign-ins people already have.
func WithClients(clients map[string]Client) Option {
	return func(keeper *Keeper) { keeper.clients = clients }
}

// WithChanged is told when a person's sign-in at a server was stored,
// removed or lost: the tools they get of it are others from then on.
func WithChanged(changed func(ctx context.Context, user, server string)) Option {
	return func(keeper *Keeper) { keeper.changed = changed }
}

// tell says that a person's sign-in at a server changed.
func (keeper *Keeper) tell(ctx context.Context, user, server string) {
	if keeper.changed != nil {
		keeper.changed(context.WithoutCancel(ctx), user, server)
	}
}

// WithClock sets the clock, for tests.
func WithClock(clock func() time.Time) Option {
	return func(keeper *Keeper) { keeper.clock = clock }
}

// WithSleep sets how the keeper waits, for tests.
func WithSleep(sleep func(ctx context.Context, wait time.Duration)) Option {
	return func(keeper *Keeper) { keeper.sleep = sleep }
}

// New returns a keeper for the servers people sign in to, each with the
// client that reaches its authorization server.
func New(entries state.Vault, sealer *vault.Sealer, servers map[string]Refresher, options ...Option) *Keeper {
	keeper := &Keeper{entries: entries, sealer: sealer, servers: servers, clock: time.Now, sleep: sleepFor}

	for _, option := range options {
		option(keeper)
	}

	return keeper
}

func sleepFor(ctx context.Context, wait time.Duration) {
	timer := time.NewTimer(wait) //nolint:golint-sl,nolintlint // A pause between two looks. Tests replace the whole function.
	defer timer.Stop()

	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}

// held is a grant as it is stored, with its secret opened.
type held struct {
	entry  state.Vaulted
	tokens vault.Tokens
}

// fresh reports whether the access token can still start a call.
func (keeper *Keeper) fresh(current held) bool {
	return current.entry.ExpiresAt.IsZero() || keeper.clock().Before(current.entry.ExpiresAt.Add(-early))
}

// alive reports whether the access token has not ended yet.
func (keeper *Keeper) alive(current held) bool {
	return current.entry.ExpiresAt.IsZero() || keeper.clock().Before(current.entry.ExpiresAt)
}

// read returns the grant of a person, or a NeededError.
func (keeper *Keeper) read(ctx context.Context, user, server string) (held, humane.Error) {
	entry, found, readErr := keeper.entries.Vaulted(ctx, state.KindGrant, user, server)
	if readErr != nil {
		return held{}, readErr
	}

	if !found || entry.State == state.GrantLost {
		return held{}, &NeededError{Server: server, Lost: found}
	}

	current := held{entry: entry}
	if openErr := keeper.sealer.Open(entry, &current.tokens); openErr != nil {
		return held{}, openErr
	}

	return current, nil
}

// Token returns the person's access token for the server. It fails with a
// NeededError if they have to connect first.
func (keeper *Keeper) Token(ctx context.Context, user, server string) (string, humane.Error) {
	current, readErr := keeper.read(ctx, user, server)
	if readErr != nil {
		return "", readErr
	}

	if keeper.fresh(current) {
		return current.tokens.Access, nil
	}

	return keeper.renew(ctx, current)
}

// Renew returns another access token than the one the server just refused,
// or fails with a NeededError if there is none to get.
func (keeper *Keeper) Renew(ctx context.Context, user, server, refused string) (string, humane.Error) {
	current, readErr := keeper.read(ctx, user, server)
	if readErr != nil {
		return "", readErr
	}

	// Somebody else was faster.
	if current.tokens.Access != refused {
		return current.tokens.Access, nil
	}

	// The server refuses a token the gateway took for good. Its end is
	// now, whatever was stored.
	current.entry.ExpiresAt = keeper.clock()

	return keeper.renew(ctx, current)
}

// renew gets the next access token, alone.
func (keeper *Keeper) renew(ctx context.Context, current held) (string, humane.Error) {
	user, server := current.entry.User, current.entry.Server

	if current.tokens.Refresh == "" {
		if keeper.alive(current) {
			return current.tokens.Access, nil
		}

		return "", keeper.lose(ctx, current)
	}

	owner := rand.Text()

	taken, holdErr := keeper.entries.Hold(ctx, user, server, owner, lease)
	if holdErr != nil {
		return "", holdErr
	}

	if !taken {
		return keeper.await(ctx, current)
	}

	defer func() {
		// The lease ends by itself if this fails.
		_ = keeper.entries.Release(context.WithoutCancel(ctx), user, server, owner)
	}()

	// The one who had the lock before may have just finished.
	latest, readErr := keeper.read(ctx, user, server)
	if readErr != nil {
		return "", readErr
	}

	if latest.entry.Version != current.entry.Version && keeper.fresh(latest) {
		return latest.tokens.Access, nil
	}

	if latest.entry.Version == current.entry.Version {
		latest.entry.ExpiresAt = current.entry.ExpiresAt
	}

	return keeper.refresh(ctx, latest)
}

// await waits for the refresh somebody else is doing.
func (keeper *Keeper) await(ctx context.Context, seen held) (string, humane.Error) {
	for waited := time.Duration(0); waited < patience && ctx.Err() == nil; waited += pause {
		keeper.sleep(ctx, pause)

		latest, readErr := keeper.read(ctx, seen.entry.User, seen.entry.Server)
		if readErr != nil {
			return "", readErr
		}

		if latest.entry.Version != seen.entry.Version {
			return latest.tokens.Access, nil
		}
	}

	if keeper.alive(seen) {
		return seen.tokens.Access, nil
	}

	return "", humane.New("Your sign-in at the MCP server "+seen.entry.Server+" is being renewed, and that takes longer than it should.",
		"Try again in a moment.")
}

// refresh asks the authorization server and stores what it gave. The
// caller holds the lock.
func (keeper *Keeper) refresh(ctx context.Context, current held) (string, humane.Error) {
	user, server := current.entry.User, current.entry.Server

	refresher, registration, setupErr := keeper.registration(ctx, server)
	if setupErr != nil {
		return keeper.unregistered(ctx, current, setupErr)
	}

	granted, refreshErr := refresher.Refresh(ctx, registration, current.tokens.Refresh)

	if _, unknown := errors.AsType[*oauth.InvalidClientError](refreshErr); unknown && registration.Registered {
		return keeper.forgotten(ctx, current)
	}

	if _, gone := errors.AsType[*oauth.InvalidGrantError](refreshErr); gone {
		// A refresh token that was used is refused. That is also what a
		// replica sees whose copy was already old.
		latest, readErr := keeper.read(ctx, user, server)
		if readErr == nil && latest.entry.Version != current.entry.Version {
			return latest.tokens.Access, nil
		}

		return "", keeper.lose(ctx, current)
	}

	if refreshErr != nil {
		return keeper.fallback(current, refreshErr)
	}

	next := current.entry
	next.UpdatedAt, next.ExpiresAt, next.State = keeper.clock(), granted.ExpiresAt, state.GrantConnected

	if len(granted.Scopes) > 0 {
		next.Scopes = granted.Scopes
	}

	tokens := vault.Tokens{Access: granted.Access, Refresh: granted.Refresh}
	if tokens.Refresh == "" {
		tokens.Refresh = current.tokens.Refresh
	}

	sealed, sealErr := keeper.sealer.Seal(next, tokens)
	if sealErr != nil {
		return "", sealErr
	}

	// The new refresh token is stored before anything uses the new access
	// token: a token that was used and then lost with a crash would leave
	// a sign-in that nobody can renew.
	written, writeErr := keeper.entries.Vault(context.WithoutCancel(ctx), sealed, current.entry.Version)
	if writeErr != nil {
		return "", writeErr
	}

	if !written {
		// The person disconnected or connected again in the meantime.
		// What is stored now is what they want.
		latest, readErr := keeper.read(ctx, user, server)
		if readErr != nil {
			return "", readErr
		}

		return latest.tokens.Access, nil
	}

	return granted.Access, nil
}

// unregistered answers a refresh for a server the gateway's registration
// can't be read for. Without a client there is no next token: once the
// one at hand has ended, only a new consent helps, and that registers the
// gateway again.
func (keeper *Keeper) unregistered(ctx context.Context, current held, problem humane.Error) (string, humane.Error) {
	if _, gone := errors.AsType[*unregisteredError](problem); gone && !keeper.alive(current) {
		return "", keeper.lose(ctx, current)
	}

	return keeper.fallback(current, problem)
}

// forgotten handles an authorization server that no longer knows a client
// the gateway registered itself. Every sign-in made with it is worthless,
// and the next consent registers a new one. A client an administrator
// entered is theirs to correct, and the sign-ins stay.
func (keeper *Keeper) forgotten(ctx context.Context, current held) (string, humane.Error) {
	if dropErr := keeper.entries.Drop(context.WithoutCancel(ctx), state.KindClient, "", current.entry.Server, keeper.clock()); dropErr != nil {
		return keeper.fallback(current, dropErr)
	}

	return "", keeper.lose(ctx, current)
}

// fallback keeps a call going with the token it has if the refresh failed
// for a reason that may pass.
func (keeper *Keeper) fallback(current held, problem humane.Error) (string, humane.Error) {
	if keeper.alive(current) {
		return current.tokens.Access, nil
	}

	return "", humane.Wrap(problem, "Your sign-in at the MCP server "+current.entry.Server+" could not be renewed.",
		"Try again.", "Connect to the server again if it keeps happening.")
}

// lose marks a grant as one the server no longer accepts, and forgets its
// tokens.
func (keeper *Keeper) lose(ctx context.Context, current held) humane.Error {
	lost := current.entry
	lost.State, lost.UpdatedAt, lost.ExpiresAt = state.GrantLost, keeper.clock(), time.Time{}

	sealed, sealErr := keeper.sealer.Seal(lost, vault.Tokens{})
	if sealErr != nil {
		return sealErr
	}

	// If somebody changed the entry, theirs is newer and stays.
	if _, writeErr := keeper.entries.Vault(context.WithoutCancel(ctx), sealed, current.entry.Version); writeErr != nil {
		return writeErr
	}

	keeper.tell(ctx, current.entry.User, current.entry.Server)

	return &NeededError{Server: current.entry.Server, Lost: true}
}

// registration returns how the gateway is registered for the server.
func (keeper *Keeper) registration(ctx context.Context, server string) (Refresher, vault.Registration, humane.Error) {
	refresher, known := keeper.servers[server]
	if !known {
		return nil, vault.Registration{}, humane.New("The MCP server "+server+" is not one that people sign in to.", "Check `mcp.servers."+server+".auth`.")
	}

	entry, found, readErr := keeper.entries.Vaulted(ctx, state.KindClient, "", server)
	if readErr != nil {
		return nil, vault.Registration{}, readErr
	}

	if !found {
		return nil, vault.Registration{}, &unregisteredError{server: server}
	}

	var registration vault.Registration
	if openErr := keeper.sealer.Open(entry, &registration); openErr != nil {
		return nil, vault.Registration{}, openErr
	}

	configured, entered := keeper.clients[server]
	if !entered || configured.ID == "" {
		return refresher, registration, nil
	}

	registration.ClientID, registration.ClientSecret, registration.Registered = configured.ID, "", false

	if configured.Secret != nil {
		secret, secretErr := configured.Secret(ctx)
		if secretErr != nil {
			return nil, vault.Registration{}, humane.Wrap(secretErr, "The secret of the gateway's client at the MCP server "+server+" can't be read.",
				"Check `mcp.servers."+server+".oauth.clientSecret`.")
		}

		registration.ClientSecret = secret
	}

	return refresher, registration, nil
}
