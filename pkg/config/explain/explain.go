// Package explain says for every value of a model where it comes from: the
// configuration, or the lock file and the provider's list behind it.
package explain

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/config/lock"
	"github.com/spechtlabs/ai-gateway/pkg/gateway/decide"
	"github.com/spechtlabs/ai-gateway/pkg/guard/retention"
	"github.com/spechtlabs/ai-gateway/pkg/identity"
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
// the result of both. An empty upstream means all that have the model.
func Explain(written *config.Config, locked *lock.File, effective *config.Config, model, upstream string) []Model {
	var found []Model

	for _, name := range slices.Sorted(maps.Keys(effective.Upstreams)) {
		if upstream != "" && upstream != name {
			continue
		}

		used, listed := entryOf(effective.Upstreams[name].Models, model)
		if !listed {
			continue
		}

		own, _ := entryOf(written.Upstreams[name].Models, model)
		described := Model{Model: model, Upstream: name, Values: values(own, lockedOf(locked, name, model), used, effective.Upstreams[name].Discount)}
		described.Values = append(described.Values,
			Value{Name: "residency", Value: cmp.Or(effective.Upstreams[name].Residency, "unknown"), Origin: fromConfig},
			required(effective, model), Access(effective, model),
		)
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

func required(settings *config.Config, model string) Value {
	rule := retention.Require(settings.DataPolicies, identity.Principal{}, []string{model})
	if rule.Retention != retention.LevelNone {
		return Value{Name: "retention", Value: "no rule", Origin: "default"}
	}

	return Value{Name: "retention", Value: "zero, needs a current proof", Origin: fromConfig + " (dataPolicies)"}
}

// Access says who may use a model. It asks the same code that decides about
// requests.
func Access(settings *config.Config, model string) Value {
	decider := decide.New(settings, retention.NewGate(nil), nil)
	allowed := func(principal identity.Principal) bool {
		return slices.ContainsFunc(decider.Models(principal), func(offered config.Model) bool { return offered.Name == model })
	}

	var people []string

	if allowed(identity.Principal{ID: "explain:nobody"}) {
		people = append(people, "everyone without a grant")
	}

	for _, grant := range settings.ModelAccess.Grants {
		principal := identity.Principal{ID: cmp.Or(grant.User, "explain:member"), Name: grant.User}
		if grant.Group != "" {
			principal.Groups = []string{grant.Group}
		}

		if allowed(principal) {
			people = append(people, cmp.Or(grant.Group, grant.User))
		}
	}

	slices.Sort(people)

	return Value{Name: "access", Value: cmp.Or(strings.Join(slices.Compact(people), ", "), "nobody"), Origin: fromConfig + " (modelAccess)"}
}
