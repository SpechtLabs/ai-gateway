// Package portal is what one person sees of the MCP servers behind the
// gateway: which ones they may use, whether they have connected their
// account, and the two things they can do about it. The dashboard and the
// `aigw mcp` commands both show this.
package portal

import (
	"context"
	"fmt"
	"strings"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/identity"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/grant"
)

// Status is where a person stands with a server.
type Status string

// The statuses.
const (
	// Ready needs nothing from the person: the server takes everybody, or
	// the gateway signs in for all.
	Ready Status = "ready"

	// Connected is a server the person has signed in to.
	Connected Status = "connected"

	// NotConnected is a server that waits for the person's sign-in.
	NotConnected Status = "not_connected"

	// Expired is a sign-in the server no longer accepts.
	Expired Status = "expired"
)

// Server is one MCP server as the configuration describes it.
type Server struct {
	// Key names the server in addresses and commands.
	Key string

	// Title and Description are for people.
	Title       string
	Description string

	// Personal is true if every person signs in themselves.
	Personal bool

	// CallsPerMinute is how many of its tools one person may call within
	// a minute. 0 is no limit.
	CallsPerMinute int
}

// Entry is one server as one person sees it.
type Entry struct {
	Server

	// URL is the address a client connects to.
	URL string

	// Status is where the person stands.
	Status Status

	// Scopes are the permissions they gave. Empty unless connected.
	Scopes []string

	// ConnectedAt is when they gave their consent, and RenewedAt when the
	// gateway last got new tokens. Zero unless connected.
	ConnectedAt time.Time
	RenewedAt   time.Time
}

// Access says who may use which server.
type Access interface {
	// Allows reports whether the person may use the server.
	Allows(principal identity.Principal, server string) bool
}

// Keeper is the part of grant.Keeper the portal needs.
type Keeper interface {
	// Connections returns the sign-ins of a person.
	Connections(ctx context.Context, user string) ([]grant.Connection, humane.Error)

	// Disconnect removes one and tells the server.
	Disconnect(ctx context.Context, user, server string) (bool, humane.Error)
}

// Starter starts a sign-in. connect.Flow is one.
type Starter interface {
	// Begin returns the address of the server's consent page.
	Begin(ctx context.Context, user, server string) (string, humane.Error)
}

// Portal answers for the people of one gateway. It is safe for concurrent
// use.
type Portal struct {
	servers []Server
	access  Access
	keeper  Keeper
	starter Starter
	gateway string
}

// Option changes how a portal is built.
type Option func(*Portal)

// WithKeeper sets where people's sign-ins are kept. Without one, no server
// can need a person's sign-in.
func WithKeeper(keeper Keeper) Option {
	return func(portal *Portal) { portal.keeper = keeper }
}

// WithStarter sets what starts a sign-in.
func WithStarter(starter Starter) Option {
	return func(portal *Portal) { portal.starter = starter }
}

// New returns a portal for the servers, in the order they are shown. The
// gateway is the address clients use.
func New(servers []Server, access Access, gateway string, options ...Option) *Portal {
	portal := &Portal{servers: servers, access: access, gateway: strings.TrimRight(gateway, "/")}

	for _, option := range options {
		option(portal)
	}

	return portal
}

// entry is a server with where a person stands.
func (portal *Portal) entry(server Server, connections map[string]grant.Connection) Entry {
	entry := Entry{Server: server, URL: portal.gateway + "/mcp/" + server.Key, Status: Ready}
	if !server.Personal {
		return entry
	}

	connection, has := connections[server.Key]

	switch {
	case !has:
		entry.Status = NotConnected
	case connection.Lost:
		entry.Status, entry.ConnectedAt = Expired, connection.ConnectedAt
	default:
		entry.Status, entry.Scopes = Connected, connection.Scopes
		entry.ConnectedAt, entry.RenewedAt = connection.ConnectedAt, connection.RenewedAt
	}

	return entry
}

// Servers returns the servers a person may use, with where they stand.
func (portal *Portal) Servers(ctx context.Context, principal identity.Principal) ([]Entry, humane.Error) {
	connections := map[string]grant.Connection{}

	if portal.keeper != nil {
		found, readErr := portal.keeper.Connections(ctx, principal.ID)
		if readErr != nil {
			return nil, readErr
		}

		for _, connection := range found {
			connections[connection.Server] = connection
		}
	}

	entries := make([]Entry, 0, len(portal.servers))

	for _, server := range portal.servers {
		if !portal.access.Allows(principal, server.Key) {
			continue
		}

		entries = append(entries, portal.entry(server, connections))
	}

	return entries, nil
}

// check finds a server the person may sign in to. A server they may not
// use is the same as one that doesn't exist.
func (portal *Portal) check(principal identity.Principal, key string) humane.Error {
	for _, server := range portal.servers {
		if server.Key != key || !portal.access.Allows(principal, key) {
			continue
		}

		if !server.Personal || portal.starter == nil || portal.keeper == nil {
			return &NothingToDoError{Server: key}
		}

		return nil
	}

	return &UnknownError{Server: key}
}

// Connect returns the address of the server's consent page for a person.
func (portal *Portal) Connect(ctx context.Context, principal identity.Principal, key string) (string, humane.Error) {
	if checkErr := portal.check(principal, key); checkErr != nil {
		return "", checkErr
	}

	return portal.starter.Begin(ctx, principal.ID, key)
}

// Disconnect removes a person's sign-in at a server. It reports whether
// the server was told, which not every server has a way for.
func (portal *Portal) Disconnect(ctx context.Context, principal identity.Principal, key string) (bool, humane.Error) {
	if checkErr := portal.check(principal, key); checkErr != nil {
		return false, checkErr
	}

	return portal.keeper.Disconnect(ctx, principal.ID, key)
}

// UnknownError is a server that doesn't exist, or that the person may not
// use. Nobody learns which.
type UnknownError struct {
	// Server is the key that was asked for.
	Server string
}

// Error implements error.
func (unknown *UnknownError) Error() string {
	return fmt.Sprintf("There is no MCP server %q that you can use.", unknown.Server)
}

// Advice implements humane.Error.
func (unknown *UnknownError) Advice() []string {
	return []string{"Run `aigw mcp list` to see the servers you can use.", "Ask an administrator if one is missing."}
}

// Cause implements humane.Error.
func (unknown *UnknownError) Cause() error { return nil } //nolint:golint-sl,nolintlint // the signature humane.Error asks for

// Display implements humane.Error.
func (unknown *UnknownError) Display() string {
	return unknown.Error() + "\n\n" + strings.Join(unknown.Advice(), "\n")
}

// NothingToDoError is a server nobody signs in to themselves.
type NothingToDoError struct {
	// Server is the key that was asked for.
	Server string
}

// Error implements error.
func (nothing *NothingToDoError) Error() string {
	return fmt.Sprintf("The MCP server %q needs no sign-in from you.", nothing.Server)
}

// Advice implements humane.Error.
func (nothing *NothingToDoError) Advice() []string {
	return []string{"It is ready to use."}
}

// Cause implements humane.Error.
func (nothing *NothingToDoError) Cause() error { return nil } //nolint:golint-sl,nolintlint // the signature humane.Error asks for

// Display implements humane.Error.
func (nothing *NothingToDoError) Display() string {
	return nothing.Error() + "\n\n" + nothing.Advice()[0]
}
