// Package diff says what a change of the configuration means in practice:
// who gains or loses which models, and which models run elsewhere or cost
// something else.
package diff

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/gateway/decide"
	"github.com/spechtlabs/ai-gateway/pkg/guard/retention"
	"github.com/spechtlabs/ai-gateway/pkg/identity"
	"github.com/spechtlabs/ai-gateway/pkg/metering/budget"
	"github.com/spechtlabs/ai-gateway/pkg/routing/route"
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

// side is one configuration with everything that answers questions about it.
type side struct {
	settings *config.Config
	decider  *decide.Decider
	routes   *route.Table
	budgets  *budget.Book
}

func newSide(settings *config.Config) side {
	return side{
		settings: settings, decider: decide.New(settings, retention.NewGate(nil), nil),
		routes: route.New(settings.Routes, settings.Upstreams), budgets: budget.New(settings.Budgets, settings.ModelGroups),
	}
}

// Compare returns the changes from one configuration to another.
func Compare(before, after *config.Config) []Change {
	old, next := newSide(before), newSide(after)

	var changes []Change

	add := func(kind, subject, left, right string) {
		if left != right {
			changes = append(changes, Change{Kind: kind, Subject: subject, Before: left, After: right})
		}
	}

	people := audience(before, after)
	for _, name := range slices.Sorted(maps.Keys(people)) {
		gained, lost := access(old, next, people[name])
		if gained != "" || lost != "" {
			changes = append(changes, Change{Kind: "access", Subject: name, Before: lost, After: gained})
		}

		add("budget", name, limits(old, people[name]), limits(next, people[name]))
	}

	for _, model := range models(before, after) {
		add("route", model, old.upstreams(model), next.upstreams(model))
		add("price", model, old.price(model), next.price(model))
		add("retention", model, old.retention(model), next.retention(model))
	}

	return changes
}

// audience returns one person for every group and user that a rule names,
// and one without any.
func audience(settings ...*config.Config) map[string]identity.Principal {
	people := map[string]identity.Principal{"everyone else": {ID: "diff:nobody"}}

	add := func(group, user string) {
		if group != "" {
			people["group "+group] = identity.Principal{ID: "diff:member", Groups: []string{group}}
		}

		if user != "" {
			people["user "+user] = identity.Principal{ID: user, Name: user}
		}
	}

	for _, configured := range settings {
		for _, grant := range configured.ModelAccess.Grants {
			add(grant.Group, grant.User)
		}

		for _, limited := range configured.Budgets {
			for _, limit := range limited.Limits {
				add(limit.Group, limit.User)
			}
		}
	}

	return people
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

func access(before, after side, person identity.Principal) (string, string) {
	names := func(side side) []string {
		granted := side.decider.Models(person)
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

func limits(side side, person identity.Principal) string {
	budgets := side.budgets.All(person, time.Unix(0, 0))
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

// upstreams describes where a model runs, per route that can apply.
func (side side) upstreams(model string) string {
	targets := side.routes.Candidates(identity.Principal{}, model)
	parts := make([]string, 0, len(targets))

	for _, target := range targets {
		parts = append(parts, target.Upstream+" ("+target.ModelID+")")
	}

	return strings.Join(parts, ", then ")
}

func (side side) price(model string) string {
	var parts []string

	for _, target := range side.routes.Candidates(identity.Principal{}, model) {
		for _, entry := range side.settings.Upstreams[target.Upstream].Models {
			if entry.Model == model {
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

func (side side) retention(model string) string {
	if retention.Require(side.settings.DataPolicies, identity.Principal{}, []string{model}).Retention == retention.LevelNone {
		return "zero retention"
	}

	return "no rule"
}
