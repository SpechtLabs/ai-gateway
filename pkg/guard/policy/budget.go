package policy

import (
	"context"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spechtlabs/sigil/pkg/policy"
)

// BudgetInput is what a policy about budgets sees.
type BudgetInput struct {
	// User is whose limits are asked for.
	User User `policy:"user"`
}

// LimitData is what comes with a limit.
type LimitData struct {
	// Budget is the name of a budget from the configuration.
	Budget string `policy:"budget"`

	// Dollars is the limit in whole US dollars.
	Dollars int64 `policy:"dollars"`
}

// UnlimitedData is what comes with a budget that is switched off.
type UnlimitedData struct {
	// Budget is the name of a budget from the configuration.
	Budget string `policy:"budget"`
}

var (
	limitBudget     = policy.NewDecision[LimitData]("limit", policy.AnyReason)
	unlimitedBudget = policy.NewDecision[UnlimitedData]("unlimited", policy.AnyReason)
)

// GatewayBudget is the kind of policies about the limits of people. The
// windows of a budget and its default stay in the configuration. Every rule
// that applies counts, and the highest limit wins. It never changes after
// the start.
var GatewayBudget = policy.NewKind[BudgetInput]("GatewayBudget",
	policy.WithVersion(1),
	policy.WithCollect(limitBudget, unlimitedBudget),
	policy.WithRecoverHostPanics(),
)

// BudgetLimit is one limit that a rule gives a person.
type BudgetLimit struct {
	// Budget is the name of the budget.
	Budget string

	// Dollars is the limit in whole US dollars. It is not used when
	// Unlimited is set.
	Dollars int64

	// Unlimited switches the budget off for the person.
	Unlimited bool

	// Reason is the reason the rule states.
	Reason string

	// Rule is the file and line of the rule.
	Rule string
}

// Budgets returns the limits the rules give a person, in the order of the
// rules. With an error the person has no limits from rules, so the defaults
// of the configuration apply: a rule that can't be evaluated must not raise
// a limit.
func (set *Set) Budgets(ctx context.Context, input BudgetInput) ([]BudgetLimit, humane.Error) {
	if set == nil || set.budgets == nil {
		return nil, nil
	}

	result, evalErr := set.budgets.Eval(ctx, input)
	if evalErr != nil {
		return nil, humane.Wrap(evalErr, "The policy about budgets could not be evaluated.", checkAdvice)
	}

	var limits []BudgetLimit

	for _, entry := range limitBudget.MatchAll(result) {
		limits = append(limits, BudgetLimit{Budget: entry.Payload.Budget, Dollars: entry.Payload.Dollars, Reason: entry.Reason, Rule: ruleOf(entry.Position)})
	}

	for _, entry := range unlimitedBudget.MatchAll(result) {
		limits = append(limits, BudgetLimit{Budget: entry.Payload.Budget, Unlimited: true, Reason: entry.Reason, Rule: ruleOf(entry.Position)})
	}

	return limits, nil
}
