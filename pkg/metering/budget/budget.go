// Package budget decides which budgets apply to a request and how high their
// limits are. What was spent lives in pkg/state.
//
//	budget.go  the limits of a user
//	window.go  when a budget starts over
//	limits.go  the file with limits of single users
package budget

import (
	"slices"
	"sync/atomic"
	"time"

	"github.com/spechtlabs/ai-gateway/pkg/config"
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

// For returns the budgets that count a request for the model, in the
// configured order.
func (book *Book) For(principal identity.Principal, model string, now time.Time) []Applied {
	return book.applied(principal, now, func(budget config.Budget) bool {
		return budget.Models == "" || match.Any(book.groups[budget.Models], model)
	})
}

// All returns every budget of the user.
func (book *Book) All(principal identity.Principal, now time.Time) []Applied {
	return book.applied(principal, now, func(config.Budget) bool { return true })
}

func (book *Book) applied(principal identity.Principal, now time.Time, counts func(config.Budget) bool) []Applied {
	var found []Applied

	for _, budget := range book.budgets {
		if !counts(budget) {
			continue
		}

		limit, applies := book.limit(budget, principal)
		if !applies {
			continue
		}

		applied := Applied{Name: budget.Name, Models: budget.Models, Limit: ToMicros(limit.Dollars), Unlimited: limit.Unlimited}
		if budget.Window.Type == config.WindowSession {
			applied.Duration = budget.Window.Duration
		} else {
			applied.Period = Current(budget.Window, now)
		}

		found = append(found, applied)
	}

	return found
}

// limit returns the first that exists: the user's own, the highest of the
// groups, the default. Without any, the budget doesn't apply.
func (book *Book) limit(budget config.Budget, principal identity.Principal) (config.Limit, bool) {
	if own, exists := book.limits.Load().get(principal, budget.Name); exists {
		return own, true
	}

	var (
		best  config.Limit
		found bool
	)

	for _, candidate := range budget.Limits {
		if candidate.User != "" && principal.Is(candidate.User) {
			return candidate.Limit, true
		}

		if candidate.Group != "" && slices.Contains(principal.Groups, candidate.Group) {
			if !found || higher(candidate.Limit, best) {
				best = candidate.Limit
			}

			found = true
		}
	}

	if found {
		return best, true
	}

	if budget.Default != nil {
		return *budget.Default, true
	}

	return config.Limit{}, false
}

func higher(limit, other config.Limit) bool {
	return !other.Unlimited && (limit.Unlimited || limit.Dollars > other.Dollars)
}

// ToMicros converts dollars from the configuration.
func ToMicros(dollars float64) cost.Micros {
	return cost.Micros(dollars*float64(cost.Dollar) + 0.5)
}
