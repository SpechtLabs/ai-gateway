// Package diff says what a change of the configuration or of the policies
// means in practice: who gains or loses which models, and which models run
// elsewhere or cost something else.
package diff

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/gateway/decide"
	"github.com/spechtlabs/ai-gateway/pkg/guard/policy"
	"github.com/spechtlabs/ai-gateway/pkg/guard/policy/survey"
	"github.com/spechtlabs/ai-gateway/pkg/guard/retention"
	"github.com/spechtlabs/ai-gateway/pkg/identity"
	"github.com/spechtlabs/ai-gateway/pkg/metering/budget"
)

// Change is one difference.
type Change struct {
	// Kind is `access`, `route`, `price`, `retention` or `budget`.
	Kind string `json:"kind"`

	// Subject is the group or the model it is about.
	Subject string `json:"subject"`

	// Before and After describe both sides.
	Before string `json:"before"`
	After  string `json:"after"`
}

// Side is a configuration with the policies that decide for it.
type Side struct {
	// Settings is the configuration.
	Settings *config.Config

	// Policies are its policies. Nil means none.
	Policies *policy.Set
}

// side is one configuration with everything that answers questions about it.
type side struct {
	settings *config.Config
	set      *policy.Set
	decider  *decide.Decider
	budgets  *budget.Book
}

func newSide(given Side) side {
	engine := policy.New()
	engine.Use(given.Policies)

	return side{
		settings: given.Settings, set: engine.Current(), decider: decide.New(given.Settings, engine, retention.NewGate(nil), nil),
		budgets: budget.New(given.Settings.Budgets, given.Settings.ModelGroups),
	}
}

// view returns what one person sees of a side.
func (side side) view(ctx context.Context, person identity.Principal) *decide.View {
	return side.decider.For(ctx, person)
}

// Compare returns the changes from one configuration and its policies to
// another. Rules can't be listed, so both sides are asked for a person
// without groups and for a person in each of the groups alone: the given
// ones, those the configurations name, and those the text of the policies
// tests a person for. A change for anybody else, such
// as a single user, is not found. See survey.Note.
func Compare(ctx context.Context, before, after Side, groups []string) []Change {
	old, next := newSide(before), newSide(after)

	var changes []Change

	add := func(kind, subject, left, right string) {
		if left != right {
			changes = append(changes, Change{Kind: kind, Subject: subject, Before: left, After: right})
		}
	}

	nobody := identity.Principal{ID: "diff:nobody"}
	asked := survey.Groups(before.Settings, slices.Concat(survey.Groups(after.Settings), groups, old.set.Groups(), next.set.Groups())...)
	people := make([]identity.Principal, 0, len(asked)+1)
	people = append(people, nobody)

	for _, group := range asked {
		people = append(people, identity.Principal{ID: "diff:member", Groups: []string{group}})
	}

	for _, person := range people {
		name := "everyone else"
		if len(person.Groups) > 0 {
			name = "group " + person.Groups[0]
		}

		gained, lost := access(ctx, old, next, person)
		if gained != "" || lost != "" {
			changes = append(changes, Change{Kind: "access", Subject: name, Before: lost, After: gained})
		}

		add("budget", name, limits(ctx, old, person), limits(ctx, next, person))
	}

	for _, model := range models(before.Settings, after.Settings) {
		add("route", model, old.upstreams(ctx, nobody, model), next.upstreams(ctx, nobody, model))
		add("price", model, old.price(ctx, nobody, model), next.price(ctx, nobody, model))
		add("retention", model, old.retention(ctx, nobody, model), next.retention(ctx, nobody, model))
	}

	return changes
}

func models(settings ...*config.Config) []string {
	var names []string

	for _, configured := range settings {
		for _, model := range configured.Models {
			names = append(names, model.Name)
		}
	}

	slices.Sort(names)

	return slices.Compact(names)
}

func access(ctx context.Context, before, after side, person identity.Principal) (string, string) {
	names := func(side side) []string {
		granted := side.view(ctx, person).Models(ctx)
		found := make([]string, 0, len(granted))

		for _, model := range granted {
			found = append(found, model.Name)
		}

		return found
	}
	old, next := names(before), names(after)
	without := func(all, known []string) string {
		return strings.Join(slices.DeleteFunc(slices.Clone(all), func(name string) bool { return slices.Contains(known, name) }), ", ")
	}

	return without(next, old), without(old, next)
}

func limits(ctx context.Context, side side, person identity.Principal) string {
	// Rules that can't be evaluated give nobody a limit.
	ruled, _ := side.set.Budgets(ctx, policy.BudgetInput{User: policy.UserOf(person)})
	budgets := side.budgets.All(person, ruled, time.Unix(0, 0))
	parts := make([]string, 0, len(budgets))

	for _, applied := range budgets {
		limit := fmt.Sprintf("$%.2f", applied.Limit.Dollars())
		if applied.Unlimited {
			limit = "unlimited"
		}

		parts = append(parts, applied.Name+" "+limit)
	}

	return strings.Join(parts, ", ")
}

// upstreams describes where a model runs for a person. A name that a rule
// answers with another model says so.
func (side side) upstreams(ctx context.Context, person identity.Principal, model string) string {
	targets, answering := side.view(ctx, person).Targets(ctx, model)
	parts := make([]string, 0, len(targets))

	for _, target := range targets {
		parts = append(parts, target.Upstream+" ("+target.ModelID+")")
	}

	described := strings.Join(parts, ", then ")
	if answering != model {
		return "as " + answering + ": " + described
	}

	return described
}

func (side side) price(ctx context.Context, person identity.Principal, model string) string {
	var parts []string

	targets, answering := side.view(ctx, person).Targets(ctx, model)

	for _, target := range targets {
		for _, entry := range side.settings.Upstreams[target.Upstream].Models {
			if entry.Model == answering {
				parts = append(parts, target.Upstream+" "+Rates(entry.Price))
			}
		}
	}

	return strings.Join(parts, ", ")
}

// Rates describes a price in dollars per million tokens.
func Rates(price config.Price) string {
	if price.Free {
		return "free"
	}

	text := func(rate *float64) string {
		if rate == nil {
			return "?"
		}

		return fmt.Sprintf("%g", *rate)
	}

	return "$" + text(price.Input) + " in / $" + text(price.Output) + " out"
}

func (side side) retention(ctx context.Context, person identity.Principal, model string) string {
	plan, planErr := side.view(ctx, person).Plan(ctx, model)

	switch {
	case planErr != nil:
		return "the rules can't be evaluated"
	case plan.Retention() == policy.RetentionNone:
		return "zero retention"
	case plan.Retention() == policy.RetentionEFS:
		return "encrypted storage only"
	default:
		return "no rule"
	}
}
