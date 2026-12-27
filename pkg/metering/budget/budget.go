// Package budget decides which budgets apply to a request and how high their
// limits are. What was spent lives in pkg/state.
//
//	budget.go  the limits of a user
//	window.go  when a budget starts over
//	limits.go  the file with limits of single users
//
// A limit comes from three places, and the first that has one wins: the
// row of the person in the limits file, the rules of the policy about
// budgets, where the highest limit counts and `unlimited` beats every
// limit, and the `default` of the budget in the configuration. A budget
// without any of them doesn't apply to the person.
package budget

import (
	"sync/atomic"
	"time"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/guard/policy"
	"github.com/spechtlabs/ai-gateway/pkg/identity"
	"github.com/spechtlabs/ai-gateway/pkg/match"
	"github.com/spechtlabs/ai-gateway/pkg/metering/cost"
)

// Applied is a budget that counts for one user.
type Applied struct {
	// Name is the budget's name.
	Name string

	// Models is the model group it counts. Empty means every model.
	Models string

	// Limit is the most the user can spend in a window, without grants.
	Limit cost.Micros

	// Unlimited is set when the user has no limit. Their spend is still
	// counted, so that a limit set later knows it.
	Unlimited bool

	// Source says where the limit comes from.
	Source Source

	// Reason is the reason the rule states, and Rule its file and line,
	// when the limit comes from a rule.
	Reason string

	// Rule is the file and line of the rule.
	Rule string

	// Period is set for fixed windows.
	Period Period

	// Duration is set for session windows.
	Duration time.Duration
}

// Book holds all budgets.
type Book struct {
	budgets []config.Budget
	groups  map[string][]string
	limits  atomic.Pointer[Limits]
}

// New returns the budgets of the configuration.
func New(budgets []config.Budget, groups map[string][]string) *Book {
	book := &Book{budgets: budgets, groups: groups}
	book.limits.Store(&Limits{})

	return book
}

// SetLimits replaces the limits from the file.
func (book *Book) SetLimits(limits *Limits) {
	book.limits.Store(limits)
}

// Source says where the limit of a person comes from.
type Source string

// The sources, in the order they win.
const (
	// SourceFile is the row of the person in the limits file.
	SourceFile Source = "userLimits"

	// SourceRule is a rule of the policy about budgets.
	SourceRule Source = "rule"

	// SourceDefault is the `default` of the budget.
	SourceDefault Source = "default"
)

// For returns the budgets that count a request for the model, in the
// configured order. The limits are what the rules of the policy about
// budgets give the person.
func (book *Book) For(principal identity.Principal, limits []policy.BudgetLimit, model string, now time.Time) []Applied {
	return book.applied(principal, limits, now, func(budget config.Budget) bool {
		return budget.Models == "" || match.Any(book.groups[budget.Models], model)
	})
}

// All returns every budget of the user.
func (book *Book) All(principal identity.Principal, limits []policy.BudgetLimit, now time.Time) []Applied {
	return book.applied(principal, limits, now, func(config.Budget) bool { return true })
}

func (book *Book) applied(principal identity.Principal, limits []policy.BudgetLimit, now time.Time, counts func(config.Budget) bool) []Applied {
	var found []Applied

	for _, budget := range book.budgets {
		if !counts(budget) {
			continue
		}

		applied, applies := book.limit(budget, principal, limits)
		if !applies {
			continue
		}

		applied.Name, applied.Models = budget.Name, budget.Models
		if budget.Window.Type == config.WindowSession {
			applied.Duration = budget.Window.Duration
		} else {
			applied.Period = Current(budget.Window, now)
		}

		found = append(found, applied)
	}

	return found
}

// limit returns the first that exists: the user's own from the limits
// file, the highest of the rules, the default. Without any, the budget
// doesn't apply.
func (book *Book) limit(budget config.Budget, principal identity.Principal, limits []policy.BudgetLimit) (Applied, bool) {
	if own, exists := book.limits.Load().get(principal, budget.Name); exists {
		return Applied{Limit: ToMicros(own.Dollars), Unlimited: own.Unlimited, Source: SourceFile}, true
	}

	var (
		best  policy.BudgetLimit
		found bool
	)

	for _, candidate := range limits {
		if candidate.Budget != budget.Name {
			continue
		}

		if !found || higher(candidate, best) {
			best = candidate
		}

		found = true
	}

	if found {
		// A rule writes whole dollars, so nothing is rounded.
		return Applied{Limit: cost.Micros(max(best.Dollars, 0)) * cost.Dollar, Unlimited: best.Unlimited, Source: SourceRule, Reason: best.Reason, Rule: best.Rule}, true
	}

	if budget.Default != nil {
		return Applied{Limit: ToMicros(budget.Default.Dollars), Unlimited: budget.Default.Unlimited, Source: SourceDefault}, true
	}

	return Applied{}, false
}

func higher(limit, other policy.BudgetLimit) bool {
	return !other.Unlimited && (limit.Unlimited || limit.Dollars > other.Dollars)
}

// ToMicros converts dollars from the configuration.
func ToMicros(dollars float64) cost.Micros {
	return cost.Micros(dollars*float64(cost.Dollar) + 0.5)
}
