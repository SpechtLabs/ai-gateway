// Package access decides which MCP servers a person may use, and how the
// gateway signs in to a server for them. Both are rules of the policies:
// the kind GatewayAccess gives people groups of servers, and the kind
// GatewayServerRoute can change the sign-in for some of them.
package access

import (
	"cmp"
	"context"
	"fmt"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/guard/access"
	rules "github.com/spechtlabs/ai-gateway/pkg/guard/policy"
	"github.com/spechtlabs/ai-gateway/pkg/identity"
)

// Policy holds the groups of servers and asks the rules.
type Policy struct {
	grouped bool
	groups  *access.Groups
	servers map[string]config.MCPServer
	engine  *rules.Engine
}

// New returns the policy of the configuration and the rules. Without an
// engine there are no rules, and nobody is granted a group.
func New(settings config.MCP, engine *rules.Engine) *Policy {
	if engine == nil {
		engine = rules.New()
	}

	return &Policy{
		grouped: len(settings.Groups) > 0, groups: access.New(settings.Groups, settings.RestrictedGroups),
		servers: settings.Servers, engine: engine,
	}
}

// GroupsOf returns the groups of servers a server belongs to, by name.
func (policy *Policy) GroupsOf(server string) []string {
	return policy.groups.Of(server)
}

// Allows reports whether the person may use the server. Without any group
// in `mcp.groups`, every server is open to everyone who can sign in. A
// server in a restricted group needs a rule that grants one of its
// restricted groups, whatever else covers it. If the rules can't be
// evaluated, nobody may use a server.
func (policy *Policy) Allows(principal identity.Principal, server string) bool {
	if !policy.grouped {
		return true
	}

	return policy.AllowedBy(policy.engine.Current(), principal, server)
}

// AllowedBy is Allows with the given policies instead of the current ones.
func (policy *Policy) AllowedBy(set *rules.Set, principal identity.Principal, server string) bool {
	if !policy.grouped {
		return true
	}

	// Evaluating a policy is work in memory that ends by itself, so it
	// needs nothing from the request's context.
	given, accessErr := set.Access(context.Background(), rules.AccessInput{User: rules.UserOf(principal)})
	if accessErr != nil {
		return false
	}

	return policy.groups.For(given.Servers).Allows(server)
}

// Route is how the gateway signs in to a server for one person.
type Route struct {
	// Audience is who the token is for, when a rule names one. Empty
	// keeps the configured one.
	Audience string

	// Reason is the reason the rule states, and Rule its file and line.
	// Both are empty when no rule applies and the configuration decides.
	Reason string

	// Rule is the file and line of the rule.
	Rule string
}

// Route asks the rules how the gateway signs in to a server for a person.
// Without a rule the server's `auth` applies. A rule can only name the
// way the server is configured for: the gateway has no other credentials
// for it. Any other rule, and rules that can't be evaluated, refuse the
// call, because the rule might have been the one that keeps a person's
// token away from the server.
func (policy *Policy) Route(ctx context.Context, user rules.User, server string) (Route, humane.Error) {
	configured := cmp.Or(policy.servers[server].Auth, config.MCPAuthNone)

	ruled, routeErr := policy.engine.Current().Server(ctx, rules.ServerInput{
		User: user, Server: rules.Server{Name: server, Groups: policy.groups.Of(server), Auth: configured},
	})
	if routeErr != nil {
		return Route{}, humane.Wrap(routeErr, fmt.Sprintf("The gateway could not check its rules for the MCP server %q, so it did not call it.", server),
			"Tell an administrator. The policies of the kind `GatewayServerRoute` have rules that contradict each other or can't be evaluated.")
	}

	if !ruled.Ruled {
		return Route{}, nil
	}

	if problem := Mismatch(server, configured, ruled); problem != "" {
		return Route{}, humane.New(problem+" The gateway did not call it.",
			fmt.Sprintf("Tell an administrator. Either the rule or `mcp.servers.%s.auth` has to change.", server))
	}

	return Route{Audience: ruled.Audience, Reason: ruled.Reason, Rule: ruled.Rule}, nil
}

// Mismatch says what is wrong with a rule for a server that is configured
// for one way to sign in, or nothing.
func Mismatch(server, configured string, ruled rules.ServerRoute) string {
	configured = cmp.Or(configured, config.MCPAuthNone)

	switch {
	case !ruled.Ruled:
		return ""
	case ruled.Auth != configured:
		return fmt.Sprintf("The rule at %s signs in to the MCP server %q with `auth: %s`, and the server is configured for `auth: %s`.",
			ruled.Rule, server, ruled.Auth, configured)
	case ruled.Audience != "" && configured != config.MCPAuthExchange:
		return fmt.Sprintf("The rule at %s names an audience for the MCP server %q, which only `auth: exchange` has.", ruled.Rule, server)
	default:
		return ""
	}
}

// UserOf returns a caller of an MCP server as policies see them, from the
// ID, the sign-in name and the groups.
func UserOf(id, name string, groups []string) rules.User {
	issuer, _, _ := strings.Cut(id, ":")
	if !strings.Contains(id, ":") {
		issuer = ""
	}

	return rules.User{ID: id, Name: strings.ToLower(name), Issuer: issuer, Groups: groups}
}
