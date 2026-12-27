// Package hub describes the models on offer for people: what a model can do,
// what it costs, who may use it and where a request for it would run.
//
// What exists comes from the configuration, and what is decided from the
// policies: who may use a model, which upstreams it takes, and which name
// stands for another model. Live facts such as health are added by whoever
// serves the list.
package hub

import (
	"context"
	"maps"
	"slices"
	"strings"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/gateway/decide"
	"github.com/spechtlabs/ai-gateway/pkg/guard/access"
	"github.com/spechtlabs/ai-gateway/pkg/guard/policy"
	"github.com/spechtlabs/ai-gateway/pkg/guard/policy/survey"
	"github.com/spechtlabs/ai-gateway/pkg/guard/retention"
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
	groups   *access.Groups
	decider  *decide.Decider
	engine   *policy.Engine
	people   func() []string
}

// Option configures a Catalog.
type Option func(*Catalog)

// WithGroups names the groups of people the hub asks the rules about, to
// say who may use a model. Without it the hub asks about the groups the
// configuration names.
func WithGroups(people func() []string) Option {
	return func(catalog *Catalog) { catalog.people = people }
}

// New reads the configuration. The engine has the policies, which can
// change at any time: every list asks the ones that are current.
func New(settings *config.Config, engine *policy.Engine, options ...Option) *Catalog {
	if engine == nil {
		engine = policy.New()
	}

	catalog := &Catalog{
		settings: settings,
		groups:   access.New(settings.ModelGroups, settings.RestrictedModelGroups),
		decider:  decide.New(settings, engine, retention.NewGate(nil), nil),
		engine:   engine,
		people:   func() []string { return nil },
	}

	for _, option := range options {
		option(catalog)
	}

	return catalog
}

// Models returns the models in the configured order. With everything it
// includes models the person may not use, so that they can ask for them.
// Models of a restricted group stay hidden from people outside of it. A
// name that a rule answers with another model is that model's entry under
// the name, with the name's own display name, description and metadata.
func (catalog *Catalog) Models(ctx context.Context, principal identity.Principal, everything bool) []Entry {
	set := catalog.engine.Current()
	view := catalog.decider.Under(ctx, set, principal)
	audience := survey.New(catalog.settings, set, catalog.people()).Audience(ctx)

	entries := make([]Entry, 0, len(catalog.settings.Models))
	names := map[string][]string{}

	for _, model := range catalog.settings.Models {
		served := model.Name
		if model.Auto != nil {
			served = model.Auto.Default
		}

		// A name whose rules can't be evaluated is left out.
		plan, planErr := view.Plan(ctx, served)
		if planErr != nil || !view.Known(plan.Model) {
			continue
		}

		allowed := view.Allows(ctx, served)
		if !allowed && (!everything || catalog.groups.Restricted(plan.Model)) {
			continue
		}

		entry := catalog.entry(ctx, view, audience, model, plan, allowed)
		if entry.Model.AliasOf != "" {
			names[plan.Model] = append(names[plan.Model], model.Name)
		}

		entries = append(entries, entry)
	}

	for index, entry := range entries {
		if entry.Model.AliasOf == "" {
			entries[index].Model.Aliases = names[entry.Model.Name]
		}
	}

	return entries
}

func (catalog *Catalog) entry(ctx context.Context, view *decide.View, audience *survey.Audience, model config.Model, plan policy.Plan, allowed bool) Entry {
	served := plan.Model
	everyone, groups := audience.Of(served)

	// What a name of its own doesn't say, the model behind it does.
	behind := catalog.described(model, served)

	entry := Entry{Model: v1alpha1.Model{
		Name:        model.Name,
		DisplayName: behind.DisplayName,
		Description: behind.Description,
		Vendor:      behind.Vendor,
		Groups:      catalog.shownGroups(served),
		Allowed:     allowed,
		Everyone:    everyone,
		GrantedTo:   groups,
		Auto:        auto(model.Auto),
		Metadata:    model.Metadata,
		RouteRule:   plan.Rule,
		RouteReason: plan.Reason,
	}}

	if model.Auto == nil && served != model.Name {
		entry.Model.AliasOf = served
	}

	if entry.Model.Vendor == "" {
		entry.Model.Vendor = known.Vendor(served)
	}

	entry.Targets, _ = view.Targets(ctx, served)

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
		catalog.narrow(ctx, view, &entry, model.Auto)
	}

	return entry
}

// described returns the entry of the inventory with the display name, the
// description and the vendor a name shows: its own, and the ones of the
// model that answers it where it has none.
func (catalog *Catalog) described(model config.Model, served string) config.Model {
	if model.Auto != nil || served == model.Name {
		return model
	}

	at := slices.IndexFunc(catalog.settings.Models, func(listed config.Model) bool { return listed.Name == served })
	if at < 0 {
		return model
	}

	behind := catalog.settings.Models[at]
	if model.DisplayName != "" {
		behind.DisplayName = model.DisplayName
	}

	if model.Description != "" {
		behind.Description = model.Description
	}

	if model.Vendor != "" {
		behind.Vendor = model.Vendor
	}

	return behind
}

// narrow makes the entry of an auto model say what holds for every model
// the name can stand for: the smallest limits, and web search only if all
// of them have it. A rule for a model the person may not use never picks
// it, so it doesn't count.
func (catalog *Catalog) narrow(ctx context.Context, view *decide.View, entry *Entry, auto *config.AutoModel) {
	for _, rule := range auto.Rules {
		if !view.Allows(ctx, rule.Model) {
			continue
		}

		targets, _ := view.Targets(ctx, rule.Model)

		for index, target := range targets {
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

// shownGroups returns the model groups a model is in, without the groups
// of everything, which say nothing about a model.
func (catalog *Catalog) shownGroups(model string) []string {
	var names []string

	for _, name := range slices.Sorted(maps.Keys(catalog.settings.ModelGroups)) {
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

// Find returns the entry of one model, by its name or by a name a rule
// answers with it, without regard to case. A name that is listed is found
// as its own entry.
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
