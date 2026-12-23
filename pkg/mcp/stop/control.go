package stop

import (
	"context"
	"slices"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/mcp/grant"
)

// Tokens removes the sign-ins people have at MCP servers. *grant.Keeper is
// one.
type Tokens interface {
	// Connections returns the sign-ins of a person.
	Connections(ctx context.Context, user string) ([]grant.Connection, humane.Error)

	// Disconnect removes a person's sign-in and tells the server's
	// authorization server. It reports whether the server was told.
	Disconnect(ctx context.Context, user, server string) (bool, humane.Error)
}

// Server is an MCP server an administrator can switch off.
type Server struct {
	// Key is the key in the configuration, and Title what people see.
	Key   string
	Title string

	// Personal is true for a server every person signs in to themselves.
	Personal bool
}

// Removed says what disconnecting a person from one server did.
type Removed struct {
	// Server is the key of the MCP server.
	Server string

	// Revoked is true if the server's authorization server confirmed that
	// it no longer accepts the tokens.
	Revoked bool
}

// Control is everything an administrator does to end access to MCP
// servers: the switches, and the sign-ins of people.
type Control struct {
	*Switch

	tokens  Tokens
	servers []Server
}

// NewControl returns a control over the servers. tokens is nil where
// nobody signs in to a server themselves.
func NewControl(lever *Switch, tokens Tokens, servers []Server) *Control {
	return &Control{Switch: lever, tokens: tokens, servers: servers}
}

// Servers returns the servers, sorted by key.
func (control *Control) Servers() []Server {
	return slices.Clone(control.servers)
}

// Server returns one server.
func (control *Control) Server(key string) (Server, bool) {
	at := slices.IndexFunc(control.servers, func(server Server) bool { return server.Key == key })
	if at < 0 {
		return Server{}, false
	}

	return control.servers[at], true
}

// Disconnect removes the sign-ins of a person, at one server or at all of
// them for an empty key. It returns what it removed. A sign-in it could
// not remove ends the work, and what was removed before stays removed.
func (control *Control) Disconnect(ctx context.Context, user, server string) ([]Removed, humane.Error) {
	removed := []Removed{}

	if control.tokens == nil {
		return removed, nil
	}

	connections, readErr := control.tokens.Connections(ctx, user)
	if readErr != nil {
		return nil, readErr
	}

	for _, connection := range connections {
		if server != "" && connection.Server != server {
			continue
		}

		revoked, endErr := control.tokens.Disconnect(ctx, user, connection.Server)
		if endErr != nil {
			return removed, endErr
		}

		removed = append(removed, Removed{Server: connection.Server, Revoked: revoked})
	}

	return removed, nil
}
