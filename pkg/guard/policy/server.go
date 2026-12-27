package policy

import (
	"context"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spechtlabs/sigil/pkg/policy"
)

// ServerInput is what a policy about the route to an MCP server sees.
type ServerInput struct {
	// User is who is calling.
	User User `policy:"user"`

	// Server is the server that is called. Its Auth is the configured way
	// to sign in.
	Server Server `policy:"server"`
}

// ViaData is what comes with a route to a server.
type ViaData struct {
	// Auth is how the gateway signs in for this person: one of the values
	// of `mcp.servers[].auth`, such as `user` or `exchange`. The server has
	// to be configured for it.
	Auth string `policy:"auth"`

	// Audience is who the token is for, with `auth: exchange`. Empty keeps
	// the configured one.
	Audience string `policy:"audience,default=\"\""`
}

var (
	viaServer        = policy.NewDecision[ViaData]("via", policy.AnyReason)
	configuredServer = policy.NewDecision[policy.None]("configured", "no_rule_matched")
)

// GatewayServerRoute is the kind of policies about what an MCP server gets
// from the gateway. Without a rule the configured sign-in applies. Two rules
// that disagree are a conflict, and the call is refused. It never changes
// after the start.
var GatewayServerRoute = policy.NewKind[ServerInput]("GatewayServerRoute",
	policy.WithVersion(1),
	policy.WithDecisions(viaServer, configuredServer),
	policy.WithDefault(configuredServer.Reason("no_rule_matched")),
	policy.WithRecoverHostPanics(),
)

// ServerRoute is what the rules say about one server for one person.
type ServerRoute struct {
	// Ruled is set when a rule applies. Without it the configuration of
	// the server decides.
	Ruled bool

	// Auth is how to sign in, as a value of `mcp.servers[].auth`.
	Auth string

	// Audience is who the token is for, or empty.
	Audience string

	// Reason is the reason the rule states.
	Reason string

	// Rule is the file and line of the rule.
	Rule string
}

// Server returns what the rules say about a server and a person. With an
// error the call has to be refused: the rule that can't be evaluated might
// have been the one that keeps a person's token away from a server.
func (set *Set) Server(ctx context.Context, input ServerInput) (ServerRoute, humane.Error) {
	if set == nil || set.servers == nil {
		return ServerRoute{}, nil
	}

	result, evalErr := set.servers.Eval(ctx, input)
	if evalErr != nil {
		return ServerRoute{}, humane.Wrap(evalErr, "The policy about routes to MCP servers could not be evaluated.",
			"Two rules that apply to the same server and person have to agree. "+checkAdvice)
	}

	via, ruled := viaServer.Match(result)
	if !ruled {
		return ServerRoute{}, nil
	}

	route := ServerRoute{Ruled: true, Auth: via.Auth, Audience: via.Audience, Reason: result.Reason}
	if len(result.Outcome) > 0 {
		route.Rule = ruleOf(result.Outcome[0].Position)
	}

	return route, nil
}
