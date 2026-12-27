// Package explain says for every value of a model where it comes from: the
// configuration, the lock file and the provider's list behind it, or a rule
// of the policies.
package explain

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/config/lock"
	"github.com/spechtlabs/ai-gateway/pkg/guard/policy"
	"github.com/spechtlabs/ai-gateway/pkg/guard/policy/survey"
)

// fromConfig is the origin of values the configuration sets.
const fromConfig = "config"

// Value is one property of a model at an upstream.
type Value struct {
	// Name is such as `price.input`.
	Name string `json:"name"`

	// Value is what the gateway uses.
	Value string `json:"value"`

	// Origin says where it comes from.
	Origin string `json:"origin"`
}

// Model describes a model at one upstream.
type Model struct {
	// Model is the name clients use.
	Model string `json:"model"`

	// Upstream is the configured name.
	Upstream string `json:"upstream"`

	// Values are in a fixed order.
	Values []Value `json:"values"`
}

// Explain compares the configuration as written with the lock file and with
// the result of both, and adds what the rules of the policies decide about
// the model for a person without groups. A name that a rule answers with
// another model is explained as that model. An empty upstream means all
// that have the model.
func Explain(ctx context.Context, written *config.Config, locked *lock.File, effective *config.Config, set *policy.Set, model, upstream string) []Model {
	var found []Model

	decided := Decided(ctx, effective, set, model)
	access := Access(ctx, effective, set, model, nil)

	answering := model
	if plan, planErr := survey.New(effective, set, nil).Plan(ctx, policy.User{}, model); planErr == nil {
		answering = plan.Model
	}

	for _, name := range slices.Sorted(maps.Keys(effective.Upstreams)) {
		if upstream != "" && upstream != name {
			continue
		}

		used, listed := entryOf(effective.Upstreams[name].Models, answering)
		if !listed {
			continue
		}

		own, _ := entryOf(written.Upstreams[name].Models, answering)
		described := Model{Model: answering, Upstream: name, Values: values(own, lockedOf(locked, name, answering), used, effective.Upstreams[name].Discount)}
		described.Values = append(described.Values, Value{Name: "residency", Value: cmp.Or(effective.Upstreams[name].Residency, "unknown"), Origin: fromConfig})
		described.Values = append(append(described.Values, decided...), access)
		found = append(found, described)
	}

	return found
}

func entryOf(entries []config.UpstreamModel, model string) (config.UpstreamModel, bool) {
	position := slices.IndexFunc(entries, func(entry config.UpstreamModel) bool { return entry.Model == model })
	if position < 0 {
		return config.UpstreamModel{}, false
	}

	return entries[position], true
}

func lockedOf(file *lock.File, upstream, model string) lock.Model {
	for _, entry := range file.Upstreams[upstream] {
		if entry.Model == model {
			return entry
		}
	}

	return lock.Model{}
}

// table collects values, and leaves out the unknown ones.
type table struct {
	sources  map[string]string
	discount config.Percent
	values   []Value
}

func (table *table) add(name, own, locked, used string) {
	if used == "" {
		return
	}

	catalog := "catalog"
	if source := table.sources[name]; source != "" {
		catalog = "catalog (" + source + ")"
	}

	origin := catalog

	switch {
	case own != "" && locked != "" && own != locked:
		origin = fromConfig + ", catalog says " + locked
	case own != "":
		origin = fromConfig
	case locked == "":
		origin = "default"
	case strings.HasPrefix(name, "price.") && used != locked:
		origin = fmt.Sprintf("%s says %s, minus the discount of %g%%", catalog, locked, float64(table.discount))
	}

	table.values = append(table.values, Value{Name: name, Value: used, Origin: origin})
}

func (table *table) rate(name string, own, locked, used *float64) {
	table.add(name, rate(own), rate(locked), rate(used))
}

func (table *table) number(name string, own, locked, used int64) {
	table.add(name, number(own), number(locked), number(used))
}

func values(own config.UpstreamModel, locked lock.Model, used config.UpstreamModel, discount config.Percent) []Value {
	found := &table{sources: locked.Sources, discount: discount}

	found.add("id", own.ID, locked.ID, used.ID)
	found.add("endpoint", own.Endpoint, locked.Endpoint, used.Endpoint)
	found.add("formats", strings.Join(own.Formats, ", "), strings.Join(locked.Formats, ", "), strings.Join(used.Formats, ", "))

	if used.Price.Free {
		found.add("price", "free", "", "free")
	}

	found.rate("price.input", own.Price.Input, locked.Price.Input, used.Price.Input)
	found.rate("price.output", own.Price.Output, locked.Price.Output, used.Price.Output)
	found.rate("price.cacheRead", own.Price.CacheRead, locked.Price.CacheRead, used.Price.CacheRead)
	found.rate("price.cacheWrite", own.Price.CacheWrite, locked.Price.CacheWrite, used.Price.CacheWrite)
	found.rate("price.cacheWrite1h", own.Price.CacheWrite1h, locked.Price.CacheWrite1h, used.Price.CacheWrite1h)
	found.add("price.tiers", tiers(own.Price), tiers(locked.Price), tiers(used.Price))
	found.number("limits.contextWindow", own.Limits.ContextWindow, locked.Limits.ContextWindow, used.Limits.ContextWindow)
	found.number("limits.maxOutput", own.Limits.MaxOutput, locked.Limits.MaxOutput, used.Limits.MaxOutput)
	found.number("quota.tokensPerMinute", own.Quota.TokensPerMinute, locked.Quota.TokensPerMinute, used.Quota.TokensPerMinute)
	found.number("quota.outputWeight", own.Quota.OutputWeight, locked.Quota.OutputWeight, used.Quota.OutputWeight)
	found.add("retires", "", locked.Retires, used.Retires)

	return found.values
}

func rate(value *float64) string {
	if value == nil {
		return ""
	}

	return strconv.FormatFloat(*value, 'f', -1, 64)
}

func number(value int64) string {
	if value == 0 {
		return ""
	}

	return strconv.FormatInt(value, 10)
}

func tiers(price config.Price) string {
	parts := make([]string, 0, len(price.Tiers))
	for _, tier := range price.Tiers {
		parts = append(parts, fmt.Sprintf("above %d: %s in, %s out", tier.AboveInputTokens, rate(tier.Input), rate(tier.Output)))
	}

	return strings.Join(parts, "; ")
}

// fromPolicies is the origin of what a rule decides.
const fromPolicies = "policies"

// origin names a rule as the origin of a value.
func origin(rule, reason string) string {
	if rule == "" {
		return fromPolicies
	}

	if reason == "" {
		return fromPolicies + " (" + rule + ")"
	}

	return fromPolicies + " (" + rule + ", " + reason + ")"
}

// Decided says what the rules decide about a model for a person without
// groups: the model that answers the name, the upstreams in order, and
// what has to be proven about data. Each value names the rule it comes
// from.
func Decided(ctx context.Context, settings *config.Config, set *policy.Set, model string) []Value {
	plan, planErr := survey.New(settings, set, nil).Plan(ctx, policy.User{}, model)
	if planErr != nil {
		return []Value{{Name: "route", Value: "the rules can't be evaluated: " + planErr.Error(), Origin: fromPolicies}}
	}

	var values []Value

	for _, hop := range plan.Chain {
		values = append(values, Value{Name: "serve", Value: hop.Name + " is answered by another model", Origin: origin(hop.Rule, hop.Reason)})
	}

	if len(plan.Chain) > 0 {
		values = append(values, Value{Name: "model", Value: plan.Model, Origin: origin(plan.Chain[len(plan.Chain)-1].Rule, "")})
	}

	steps := make([]string, 0, len(plan.Steps))

	for _, step := range plan.Steps {
		if step.Until != nil {
			steps = append(steps, fmt.Sprintf("%s until %d%% of its quota", step.Upstream, *step.Until))

			continue
		}

		steps = append(steps, step.Upstream)
	}

	values = append(values, Value{Name: "route", Value: cmp.Or(strings.Join(steps, ", then "), "no rule routes it"), Origin: origin(plan.Rule, plan.Reason)})

	if len(plan.Requirements) == 0 {
		return append(values, Value{Name: "retention", Value: "no rule", Origin: "default"})
	}

	for _, requirement := range plan.Requirements {
		values = append(values, Value{Name: "require", Value: describe(requirement), Origin: origin(requirement.Rule, requirement.Reason)})
	}

	return values
}

// describe says what a requirement about data asks for.
func describe(requirement policy.Requirement) string {
	var parts []string

	switch requirement.Retention {
	case policy.RetentionNone:
		parts = append(parts, "zero retention, needs a current proof")
	case policy.RetentionEFS:
		parts = append(parts, "encrypted storage only, needs a current proof")
	case policy.RetentionStandard:
	}

	if requirement.Residency != "" {
		parts = append(parts, "data stays in "+requirement.Residency)
	}

	if len(requirement.Allow) > 0 {
		parts = append(parts, "allows "+strings.Join(requirement.Allow, ", "))
	}

	return strings.Join(parts, "; ")
}

// Access says who may use a model: whether a person without groups may,
// and the groups whose people may, of the given ones and those the
// configuration names. Rules for single users are not found.
func Access(ctx context.Context, settings *config.Config, set *policy.Set, model string, groups []string) Value {
	asked := survey.New(settings, set, groups)

	// Access is that of the model that answers the name.
	answering := model
	if plan, planErr := asked.Plan(ctx, policy.User{}, model); planErr == nil {
		answering = plan.Model
	}

	everyone, granted := asked.Audience(ctx).Of(answering)
	if !everyone {
		return Value{Name: "access", Value: cmp.Or(strings.Join(granted, ", "), "nobody who was asked for"), Origin: fromPolicies}
	}

	// A rule can leave a group out of what everybody else gets.
	without := slices.DeleteFunc(asked.Groups(), func(group string) bool { return slices.Contains(granted, group) })
	if len(without) > 0 {
		return Value{Name: "access", Value: "everyone but " + strings.Join(without, ", "), Origin: fromPolicies}
	}

	return Value{Name: "access", Value: "everyone", Origin: fromPolicies}
}
