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
	// Names are names of models, or patterns such as `claude-*`.
	Names []string `policy:"names"`

	// Except are names or patterns the grant leaves out.
	Except []string `policy:"except,default=[]"`
}

// ServersData is what comes with a grant of MCP servers.
type ServersData struct {
	// Names are the keys of MCP servers, or patterns such as `jira-*`.
	Names []string `policy:"names"`

	// Except are keys or patterns the grant leaves out.
	Except []string `policy:"except,default=[]"`
}

var (
	grantModels  = policy.NewDecision[ModelsData]("models", policy.AnyReason)
	grantServers = policy.NewDecision[ServersData]("servers", policy.AnyReason)
)

// GatewayAccess is the kind of policies about who may use which models and
// which MCP servers. Every rule that applies adds what it grants. It never changes after the start.
var GatewayAccess = policy.NewKind[AccessInput]("GatewayAccess",
	policy.WithVersion(1),
	policy.WithCollect(grantModels, grantServers),
	policy.WithRecoverHostPanics(),
)

// Grant is what one rule gives a person: models or MCP servers.
type Grant struct {
	// Names are the names or patterns the rule grants.
	Names []string

	// Except are the names or patterns it leaves out.
	Except []string

	// Reason is the reason the rule states.
	Reason string

	// Rule is the file and line of the rule.
	Rule string
}

// Access is everything the rules give one person.
type Access struct {
	// Models are the grants of models, in the order of the rules.
	Models []Grant

	// Servers are the grants of MCP servers.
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
		access.Models = append(access.Models, Grant{Names: entry.Payload.Names, Except: entry.Payload.Except, Reason: entry.Reason, Rule: ruleOf(entry.Position)})
	}

	for _, entry := range grantServers.MatchAll(result) {
		access.Servers = append(access.Servers, Grant{Names: entry.Payload.Names, Except: entry.Payload.Except, Reason: entry.Reason, Rule: ruleOf(entry.Position)})
	}

	return access, nil
}
