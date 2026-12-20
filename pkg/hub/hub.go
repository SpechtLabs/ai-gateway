// Package hub describes the models on offer for people: what a model can do,
// what it costs, who may use it and where a request for it would run.
//
// Everything comes from the configuration. Live facts such as health are
// added by whoever serves the list.
package hub

import (
	"maps"
	"slices"
	"strings"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/guard/access"
	"github.com/spechtlabs/ai-gateway/pkg/identity"
	"github.com/spechtlabs/ai-gateway/pkg/match"
	"github.com/spechtlabs/ai-gateway/pkg/metering/catalog/known"
	"github.com/spechtlabs/ai-gateway/pkg/routing/route"
)

// Entry is a model with the upstreams its route names.
type Entry struct {
	// Model is the description. Its Route has one step per target.
	Model v1alpha1.Model

	// Targets are the upstreams in order of preference, one per step of
	// Model.Route.
	Targets []route.Target
}

// Catalog answers what the hub shows.
type Catalog struct {
	settings *config.Config
	access   *access.Policy
	routes   *route.Table
}

// New reads the configuration.
func New(settings *config.Config) *Catalog {
	return &Catalog{
		settings: settings,
		access:   access.New(settings.ModelGroups, settings.ModelAccess),
		routes:   route.New(settings.Routes, settings.Upstreams),
	}
}

// Models returns the models in the configured order. With everything it
// includes models the person may not use, so that they can ask for them.
// Models of a restricted group stay hidden from people outside of it.
func (catalog *Catalog) Models(principal identity.Principal, everything bool) []Entry {
	entries := make([]Entry, 0, len(catalog.settings.Models))

	for _, model := range catalog.settings.Models {
		served := model.Name
		if model.Auto != nil {
			served = model.Auto.Default
		}

		allowed := catalog.access.Allows(principal, served)
		if !allowed && (!everything || catalog.access.Restricted(served)) {
			continue
		}

		entries = append(entries, catalog.entry(principal, model, served, allowed))
	}

	return append(entries, catalog.listedAliases(entries)...)
}

// listedAliases returns an entry for each alias that has a display name or
// metadata and whose model is among the entries. It is that model's entry
// under the alias's name.
func (catalog *Catalog) listedAliases(entries []Entry) []Entry {
	var listed []Entry

	for _, name := range slices.Sorted(maps.Keys(catalog.settings.Aliases)) {
		alias := catalog.settings.Aliases[name]

		at := slices.IndexFunc(entries, func(entry Entry) bool { return entry.Model.Name == alias.Model })
		if at < 0 || !alias.Listed() {
			continue
		}

		entry := entries[at]
		entry.Model.Name, entry.Model.AliasOf, entry.Model.Aliases, entry.Model.Metadata = name, alias.Model, nil, alias.Metadata

		if alias.DisplayName != "" {
			entry.Model.DisplayName = alias.DisplayName
		}

		listed = append(listed, entry)
	}

	return listed
}

func (catalog *Catalog) entry(principal identity.Principal, model config.Model, served string, allowed bool) Entry {
	everyone, groups := catalog.access.Audience(served)

	entry := Entry{Model: v1alpha1.Model{
		Name:        model.Name,
		DisplayName: model.DisplayName,
		Description: model.Description,
		Vendor:      model.Vendor,
		Aliases:     catalog.aliases(model.Name),
		Groups:      catalog.groups(served),
		Allowed:     allowed,
		Everyone:    everyone,
		GrantedTo:   groups,
		Auto:        auto(model.Auto),
		Metadata:    model.Metadata,
	}}

	if entry.Model.Vendor == "" {
		entry.Model.Vendor = known.Vendor(served)
	}

	entry.Targets = catalog.routes.Candidates(principal, served)

	for index, target := range entry.Targets {
		upstream := catalog.settings.Upstreams[target.Upstream]
		settings := catalog.configured(target.Upstream, served)
		step := v1alpha1.ModelRoute{
			Upstream:  target.Upstream,
			Type:      string(upstream.Type),
			Residency: upstream.Residency,
			Formats:   formats(target),
			Price:     price(settings.Price),
			ModelID:   target.ModelID,
		}

		entry.Model.Route = append(entry.Model.Route, step)
		entry.Model.ContextWindow = smaller(entry.Model.ContextWindow, target.ContextWindow)
		entry.Model.MaxOutput = smaller(entry.Model.MaxOutput, target.MaxOutput)

		if index == 0 {
			entry.Model.Price, entry.Model.Formats = step.Price, step.Formats
			entry.Model.WebSearch, entry.Model.Retires = target.WebSearch, settings.Retires
		}
	}

	if model.Auto != nil {
		catalog.narrow(principal, &entry, model.Auto)
	}

	return entry
}

// narrow makes the entry of an auto model say what holds for every model
// the name can stand for: the smallest limits, and web search only if all
// of them have it. A rule for a model the person may not use never picks
// it, so it doesn't count.
func (catalog *Catalog) narrow(principal identity.Principal, entry *Entry, auto *config.AutoModel) {
	for _, rule := range auto.Rules {
		if !catalog.access.Allows(principal, rule.Model) {
			continue
		}

		for index, target := range catalog.routes.Candidates(principal, rule.Model) {
			entry.Model.ContextWindow = smaller(entry.Model.ContextWindow, target.ContextWindow)
			entry.Model.MaxOutput = smaller(entry.Model.MaxOutput, target.MaxOutput)

			if index == 0 {
				entry.Model.WebSearch = entry.Model.WebSearch && target.WebSearch
			}
		}
	}
}

func (catalog *Catalog) configured(upstream, model string) config.UpstreamModel {
	for _, entry := range catalog.settings.Upstreams[upstream].Models {
		if entry.Model == model {
			return entry
		}
	}

	return config.UpstreamModel{}
}

func (catalog *Catalog) aliases(model string) []string {
	var names []string

	for alias, target := range catalog.settings.Aliases {
		if target.Model == model {
			names = append(names, alias)
		}
	}

	slices.Sort(names)

	return names
}

func (catalog *Catalog) groups(model string) []string {
	var names []string

	for _, name := range slices.Sorted(maps.Keys(catalog.settings.ModelGroups)) {
		// A group of everything says nothing about a model.
		patterns := catalog.settings.ModelGroups[name]
		if match.Any(patterns, model) && !slices.Contains(patterns, "*") {
			names = append(names, name)
		}
	}

	return names
}

func auto(configured *config.AutoModel) *v1alpha1.AutoModel {
	if configured == nil {
		return nil
	}

	described := &v1alpha1.AutoModel{Default: configured.Default}
	for _, rule := range configured.Rules {
		described.Rules = append(described.Rules, v1alpha1.AutoRule{
			Model: rule.Model, MaxPromptBytes: rule.MaxPromptBytes, Tools: rule.Tools, Effort: rule.Effort,
		})
	}

	return described
}

func formats(target route.Target) []string {
	names := make([]string, 0, len(target.Formats))
	for _, format := range target.Formats {
		names = append(names, string(format))
	}

	return names
}

// price converts a price for display. A price without rates has nothing to
// show, which happens before `aigw config resolve` ran.
func price(configured config.Price) *v1alpha1.ModelPrice {
	if configured.Free {
		return &v1alpha1.ModelPrice{Free: true}
	}

	if configured.Input == nil && configured.Output == nil {
		return nil
	}

	shown := &v1alpha1.ModelPrice{}
	shown.Input, shown.Output, shown.CacheRead, shown.CacheWrite = rates(configured.Rates)

	for _, tier := range configured.Tiers {
		step := v1alpha1.PriceTier{AboveInputTokens: tier.AboveInputTokens}
		step.Input, step.Output, step.CacheRead, step.CacheWrite = rates(tier.Rates)
		shown.Tiers = append(shown.Tiers, step)
	}

	return shown
}

// rates fills cache prices the way billing does: a missing one costs what
// new input costs.
func rates(configured config.Rates) (float64, float64, float64, float64) {
	value := func(rate *float64, otherwise float64) float64 {
		if rate == nil {
			return otherwise
		}

		return *rate
	}

	input := value(configured.Input, 0)

	return input, value(configured.Output, 0), value(configured.CacheRead, input), value(configured.CacheWrite, input)
}

// smaller ignores 0, which means unknown. A model can be smaller at one
// upstream than at another, so the smallest counts.
func smaller(left, right int64) int64 {
	if left == 0 || right == 0 {
		return max(left, right)
	}

	return min(left, right)
}

// Find returns the entry of one model, by name or alias, without regard to
// case. An alias that is listed is found as its own entry.
func Find(entries []Entry, name string) (Entry, bool) {
	for _, entry := range entries {
		if strings.EqualFold(entry.Model.Name, name) {
			return entry, true
		}
	}

	for _, entry := range entries {
		if strings.EqualFold(entry.Model.Name, name) || slices.ContainsFunc(entry.Model.Aliases, func(alias string) bool { return strings.EqualFold(alias, name) }) {
			return entry, true
		}
	}

	return Entry{}, false
}
