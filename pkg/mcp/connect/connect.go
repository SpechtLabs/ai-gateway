// Package connect is how a person gives the gateway access to their
// account at an MCP server: the gateway sends their browser to the
// server's authorization server, and takes the answer back.
//
// The answer comes back through the person's browser, which is where an
// attacker gets a say. Somebody who starts a sign-in and sends the link to
// another person wants that person's consent to end up in their own
// account. So a sign-in is finished only in the browser session of the
// person who started it: the state in the link names them, the callback
// asks who is signed in, and anybody else is told that the link was made
// for somebody else. A state works once and for ten minutes.
package connect

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/mcp/grant"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/oauth"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/vault"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// Lifetime is how long a link to a server's consent page is good for.
const Lifetime = 10 * time.Minute

// CallbackPath is where the server's authorization server sends the
// browser back to, below the address of the dashboard. It never changes,
// because administrators enter it at authorization servers.
const CallbackPath = "/auth/mcp/callback"

// DocumentPath is where the gateway describes itself as an OAuth client,
// for authorization servers that read a metadata document.
const DocumentPath = "/oauth/client.json"

// Values keeps small values for a while. `state.Admin` is one.
type Values interface {
	// Put stores a value for a time.
	Put(ctx context.Context, key string, value []byte, keep time.Duration) humane.Error

	// Take reads a value, and removes it if asked. A missing one is nil.
	Take(ctx context.Context, key string, remove bool) ([]byte, humane.Error)
}

// Authority is the part of oauth.Client a flow needs.
type Authority interface {
	// Discover finds the authorization server of an MCP server.
	Discover(ctx context.Context, server, document string) (oauth.Metadata, humane.Error)

	// Registration returns how the gateway acts there.
	Registration(ctx context.Context, found oauth.Metadata, configured vault.Registration, redirect, document string) (vault.Registration, humane.Error)

	// Exchange trades the code of a consent for tokens.
	Exchange(ctx context.Context, registration vault.Registration, redirect, code, verifier string) (oauth.Grant, humane.Error)
}

// Server is one MCP server people sign in to.
type Server struct {
	// URL is the server's MCP address.
	URL string

	// Authority reaches its authorization server.
	Authority Authority

	// ClientID is a client an administrator registered. Secret returns
	// its secret, and is nil for a public client.
	ClientID string
	Secret   func(ctx context.Context) (string, humane.Error)

	// Scopes, MetadataURL and Resource are the server's `oauth` settings.
	Scopes      []string
	MetadataURL string
	Resource    string
}

// Flow starts and finishes sign-ins. It is safe for concurrent use.
type Flow struct {
	values   Values
	entries  state.Vault
	sealer   *vault.Sealer
	keeper   *grant.Keeper
	servers  map[string]Server
	base     string
	clock    func() time.Time
	document bool
}

// Option changes how a flow is built.
type Option func(*Flow)

// WithClock sets the clock, for tests.
func WithClock(clock func() time.Time) Option {
	return func(flow *Flow) { flow.clock = clock }
}

// New returns a flow. The base is the address of the dashboard, which the
// callback is below.
func New(values Values, entries state.Vault, sealer *vault.Sealer, keeper *grant.Keeper, servers map[string]Server, base string, options ...Option) *Flow {
	flow := &Flow{
		values: values, entries: entries, sealer: sealer, keeper: keeper, servers: servers,
		base: strings.TrimRight(base, "/"), clock: time.Now,
	}

	// An authorization server fetches the document itself, and only from
	// an address with TLS.
	flow.document = strings.HasPrefix(flow.base, "https://")

	for _, option := range options {
		option(flow)
	}

	return flow
}

// Redirect is the address authorization servers send the browser back to.
func (flow *Flow) Redirect() string { return flow.base + CallbackPath }

// started is what the gateway remembers between the two halves.
type started struct {
	User     string   `json:"user"`
	Server   string   `json:"server"`
	Verifier string   `json:"verifier"`
	Issuer   string   `json:"issuer"`
	Scopes   []string `json:"scopes,omitempty"`
}

func stateKey(text string) string {
	digest := sha256.Sum256([]byte(text))

	return "mcp-connect:" + hex.EncodeToString(digest[:])
}

// Begin returns the address of the server's consent page for the person.
func (flow *Flow) Begin(ctx context.Context, user, server string) (string, humane.Error) {
	settings, known := flow.servers[server]
	if !known {
		return "", humane.New(fmt.Sprintf("The MCP server %q is not one that people sign in to.", server), "Pick a server from the list under Connections.")
	}

	registration, issuer, registerErr := flow.registration(ctx, server, settings)
	if registerErr != nil {
		return "", registerErr
	}

	text, stateErr := oauth.Random()
	if stateErr != nil {
		return "", stateErr
	}

	verifier, challenge, verifierErr := oauth.Verifier()
	if verifierErr != nil {
		return "", verifierErr
	}

	scopes := settings.Scopes
	if len(scopes) == 0 {
		scopes = registration.Scopes
	}

	// The values always encode.
	remembered, _ := json.Marshal(started{User: user, Server: server, Verifier: verifier, Issuer: issuer, Scopes: scopes})

	if putErr := flow.values.Put(ctx, stateKey(text), remembered, Lifetime); putErr != nil {
		return "", putErr
	}

	return oauth.AuthorizationURL(registration, flow.Redirect(), text, challenge, scopes), nil
}

// registration returns how the gateway acts at the server's authorization
// server, and that server's issuer. The first sign-in finds it out and
// stores it. Every later one uses what is stored, so that a server can't
// send later sign-ins somewhere else.
func (flow *Flow) registration(ctx context.Context, server string, settings Server) (vault.Registration, string, humane.Error) {
	entry, found, readErr := flow.entries.Vaulted(ctx, state.KindClient, "", server)
	if readErr != nil {
		return vault.Registration{}, "", readErr
	}

	configured := vault.Registration{ClientID: settings.ClientID}

	if settings.Secret != nil {
		secret, secretErr := settings.Secret(ctx)
		if secretErr != nil {
			return vault.Registration{}, "", humane.Wrap(secretErr, "The secret of the gateway's client at the MCP server "+server+" can't be read.",
				"Check `mcp.servers."+server+".oauth.clientSecret`.")
		}

		configured.ClientSecret = secret
	}

	if found {
		var stored vault.Registration
		if openErr := flow.sealer.Open(entry, &stored); openErr != nil {
			return vault.Registration{}, "", openErr
		}

		// A client an administrator has changed since replaces what the
		// gateway had. The endpoints stay.
		if configured.ClientID == "" || configured.ClientID == stored.ClientID && configured.ClientSecret == stored.ClientSecret {
			return stored, entry.Issuer, nil
		}

		stored.ClientID, stored.ClientSecret, stored.Registered = configured.ClientID, configured.ClientSecret, false

		return flow.pin(ctx, server, entry.Issuer, stored, entry.Version)
	}

	discovered, discoverErr := settings.Authority.Discover(ctx, settings.URL, settings.MetadataURL)
	if discoverErr != nil {
		return vault.Registration{}, "", humane.Wrap(discoverErr, "The gateway can't find out how to sign in at the MCP server "+server+".",
			"Ask an administrator to check `mcp.servers."+server+".oauth`.")
	}

	switch settings.Resource {
	case "":
		configured.Resource = discovered.Resource
	case "none":
	default:
		configured.Resource = settings.Resource
	}

	document := ""
	if flow.document {
		document = flow.base + DocumentPath
	}

	registration, registerErr := settings.Authority.Registration(ctx, discovered, configured, flow.Redirect(), document)
	if registerErr != nil {
		return vault.Registration{}, "", registerErr
	}

	return flow.pin(ctx, server, discovered.Issuer, registration, entry.Version)
}

// pin stores a registration. If another replica stored one at the same
// moment, that one is used.
func (flow *Flow) pin(ctx context.Context, server, issuer string, registration vault.Registration, expected int64) (vault.Registration, string, humane.Error) {
	now := flow.clock()

	sealed, sealErr := flow.sealer.Seal(state.Vaulted{Kind: state.KindClient, Server: server, Issuer: issuer, ConnectedAt: now, UpdatedAt: now}, registration)
	if sealErr != nil {
		return vault.Registration{}, "", sealErr
	}

	written, writeErr := flow.entries.Vault(ctx, sealed, expected)
	if writeErr != nil {
		return vault.Registration{}, "", writeErr
	}

	if written {
		return registration, issuer, nil
	}

	entry, _, readErr := flow.entries.Vaulted(ctx, state.KindClient, "", server)
	if readErr != nil {
		return vault.Registration{}, "", readErr
	}

	var stored vault.Registration
	if openErr := flow.sealer.Open(entry, &stored); openErr != nil {
		return vault.Registration{}, "", openErr
	}

	return stored, entry.Issuer, nil
}

// Finish takes what the browser brought back from the authorization
// server, for the person who is signed in to the dashboard. It returns the
// server that is now connected, or a StoppedError.
func (flow *Flow) Finish(ctx context.Context, user string, answer url.Values) (string, humane.Error) {
	expired := &StoppedError{
		Outcome: Expired, problem: "This sign-in link has expired or was already used.",
		advice: "Links are good for ten minutes and work once. Start again under Connections, or with `aigw mcp connect`.",
	}

	text := answer.Get("state")
	if text == "" {
		return "", expired
	}

	// It is taken away whatever follows, so that it works once.
	remembered, takeErr := flow.values.Take(ctx, stateKey(text), true)
	if takeErr != nil {
		return "", takeErr
	}

	var begun started
	if remembered == nil || json.Unmarshal(remembered, &begun) != nil {
		return "", expired
	}

	if begun.User != user {
		return "", &StoppedError{
			Outcome: OtherUser, Server: begun.Server, problem: "This sign-in link was made for somebody else.",
			advice: "Nothing was connected. If somebody sent you this link, don't use it. To connect your own account, start under Connections.",
		}
	}

	if stopped := flow.refused(begun, answer); stopped != nil {
		return "", stopped
	}

	settings := flow.servers[begun.Server]
	if settings.Authority == nil {
		return "", expired
	}

	registration, _, registerErr := flow.registration(ctx, begun.Server, settings)
	if registerErr != nil {
		return "", registerErr
	}

	granted, exchangeErr := settings.Authority.Exchange(ctx, registration, flow.Redirect(), answer.Get("code"), begun.Verifier)

	// A client the gateway registered itself and the authorization server
	// has forgotten is registered again with the next try.
	if _, unknown := errors.AsType[*oauth.InvalidClientError](exchangeErr); unknown && registration.Registered {
		if dropErr := flow.entries.Drop(context.WithoutCancel(ctx), state.KindClient, "", begun.Server, flow.clock()); dropErr != nil {
			return "", dropErr
		}
	}

	if exchangeErr != nil {
		return "", &StoppedError{
			Outcome: Refused, Server: begun.Server, Detail: exchangeErr.Error(),
			problem: "The MCP server " + begun.Server + " didn't finish the sign-in.", advice: "Try again. " + strings.Join(exchangeErr.Advice(), " "),
		}
	}

	if saveErr := flow.keeper.Save(ctx, user, begun.Server, begun.Issuer, granted, begun.Scopes); saveErr != nil {
		return "", saveErr
	}

	return begun.Server, nil
}

// refused reads an answer that carries no code, or one from somebody
// other than the authorization server that was asked.
func (flow *Flow) refused(begun started, answer url.Values) *StoppedError {
	// The issuer in the answer is what tells a mixed-up authorization
	// server apart (RFC 9207). One that is named has to be the right one.
	if named := answer.Get("iss"); named != "" && strings.TrimRight(named, "/") != strings.TrimRight(begun.Issuer, "/") {
		return &StoppedError{
			Outcome: Refused, Server: begun.Server, Detail: short("The answer names the issuer " + named + ", and the gateway asked " + begun.Issuer + "."),
			problem: "The answer came from another authorization server than the one the gateway asked.",
			advice:  "Nothing was connected. Tell an administrator: this should not happen.",
		}
	}

	problem := answer.Get("error")

	switch {
	case slices.Contains([]string{"access_denied", "consent_required", "interaction_required"}, problem):
		return &StoppedError{
			Outcome: Canceled, Server: begun.Server, problem: "You didn't give the gateway access, so nothing was connected.",
			advice: "Start again under Connections if you change your mind.",
		}
	case problem != "" || answer.Get("code") == "":
		return &StoppedError{
			Outcome: Refused, Server: begun.Server, Detail: short(problem + " " + answer.Get("error_description")),
			problem: "The MCP server " + begun.Server + " refused the sign-in.", advice: "Try again, and tell an administrator if it keeps happening.",
		}
	}

	return nil
}

// short makes text from a query safe to show.
func short(text string) string {
	kept := strings.TrimSpace(strings.Map(func(sign rune) rune {
		if sign < ' ' || sign == 0x7f {
			return -1
		}

		return sign
	}, text))

	if len(kept) > 200 {
		kept = kept[:200]
	}

	return kept
}
