package policy

import (
	"context"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spechtlabs/sigil/pkg/policy"
)

// AccessInput is what a policy about access sees.
type AccessInput struct {
	// User is who is asking.
	User User `policy:"user"`
}

// ModelsData is what comes with a grant of models.
type ModelsData struct {
	// Groups are names of model groups.
	Groups []string `policy:"groups"`
}

// ServersData is what comes with a grant of MCP servers.
type ServersData struct {
	// Groups are names of groups of MCP servers.
	Groups []string `policy:"groups"`
}

var (
	grantModels  = policy.NewDecision[ModelsData]("models", policy.AnyReason)
	grantServers = policy.NewDecision[ServersData]("servers", policy.AnyReason)
)

// GatewayAccess is the kind of policies about who may use which model
// groups and which groups of MCP servers. Every rule that applies adds what
// it grants. It never changes after the start.
var GatewayAccess = policy.NewKind[AccessInput]("GatewayAccess",
	policy.WithVersion(1),
	policy.WithCollect(grantModels, grantServers),
	policy.WithRecoverHostPanics(),
)

// Grant is one group that a rule gives a person.
type Grant struct {
	// Group is the model group or the group of MCP servers.
	Group string

	// Reason is the reason the rule states.
	Reason string

	// Rule is the file and line of the rule.
	Rule string
}

// Access is everything the rules give one person.
type Access struct {
	// Models are the granted model groups, in the order of the rules.
	Models []Grant

	// Servers are the granted groups of MCP servers.
	Servers []Grant
}

// Access returns what the rules give a person. Without a policy of the kind
// nobody gets anything. With an error the person gets nothing either: a rule
// that can't be evaluated must not open a model.
func (set *Set) Access(ctx context.Context, input AccessInput) (Access, humane.Error) {
	if set == nil || set.access == nil {
		return Access{}, nil
	}

	result, evalErr := set.access.Eval(ctx, input)
	if evalErr != nil {
		return Access{}, humane.Wrap(evalErr, "The policy about access could not be evaluated.", checkAdvice)
	}

	var access Access

	for _, entry := range grantModels.MatchAll(result) {
		access.Models = append(access.Models, grantsOf(entry.Payload.Groups, entry.Reason, entry.Position)...)
	}

	for _, entry := range grantServers.MatchAll(result) {
		access.Servers = append(access.Servers, grantsOf(entry.Payload.Groups, entry.Reason, entry.Position)...)
	}

	return access, nil
}

// grantsOf returns one grant per group of a rule.
func grantsOf(groups []string, reason string, position policy.Position) []Grant {
	grants := make([]Grant, 0, len(groups))

	for _, group := range groups {
		grants = append(grants, Grant{Group: group, Reason: reason, Rule: ruleOf(position)})
	}

	return grants
}
