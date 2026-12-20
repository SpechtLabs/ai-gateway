package catalog

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/match"
	"github.com/spechtlabs/ai-gateway/pkg/metering/catalog/known"
)

// Resolver asks the sources.
type Resolver struct {
	sources []Source
	clock   func() time.Time
}

// Option configures a Resolver.
type Option func(*Resolver)

// WithClock injects the clock, which decides whether a model retires soon.
func WithClock(clock func() time.Time) Option {
	return func(resolver *Resolver) { resolver.clock = clock }
}

// New returns a resolver. Sources with the same role are asked in order.
func New(sources []Source, options ...Option) *Resolver {
	resolver := &Resolver{sources: sources, clock: time.Now}
	for _, option := range options {
		option(resolver)
	}

	return resolver
}

// Resolve is New and Resolver.Resolve in one call.
func Resolve(ctx context.Context, settings *config.Config, sources ...Source) ([]Entry, []Warning, humane.Error) {
	return New(sources).Resolve(ctx, settings)
}

// Resolve returns an entry for every model at every upstream that a route can
// send it to, sorted by upstream and in the order of `models`. A source that
// doesn't answer becomes a warning, so that the others still count. Don't
// write a lock file while a warning is blocking.
func (resolver *Resolver) Resolve(ctx context.Context, settings *config.Config) ([]Entry, []Warning, humane.Error) {
	if settings == nil {
		return nil, nil, humane.New("There is no configuration to resolve.", "Load the configuration first.")
	}

	var (
		entries  []Entry
		warnings []Warning
	)

	for _, name := range slices.Sorted(maps.Keys(settings.Upstreams)) {
		upstream := settings.Upstreams[name]

		for _, model := range settings.Models {
			if model.Auto != nil || !routed(settings.Routes, model.Name, name) {
				continue
			}

			entry, found := resolver.entry(ctx, name, upstream, configured(upstream, model.Name))
			entries = append(entries, entry)
			warnings = append(warnings, found...)
		}
	}

	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, nil, humane.Wrap(ctxErr, "Looking up the models ended early.", "Try again.")
	}

	return entries, warnings, nil
}

// routed reports whether a route can send the model to the upstream. The
// first route without groups is the last one that counts.
func routed(routes []config.Route, model, upstream string) bool {
	for _, route := range routes {
		if !match.Any(route.Models, model) {
			continue
		}

		if slices.Contains(route.Upstreams, upstream) {
			return true
		}

		if len(route.Groups) == 0 {
			return false
		}
	}

	return false
}

func configured(upstream config.Upstream, model string) config.UpstreamModel {
	for _, entry := range upstream.Models {
		if entry.Model == model {
			return entry
		}
	}

	return config.UpstreamModel{Model: model}
}

// entry merges everything known about one model at one upstream.
func (resolver *Resolver) entry(ctx context.Context, name string, upstream config.Upstream, settings config.UpstreamModel) (Entry, []Warning) {
	entry := Entry{Upstream: name, Model: settings.Model, Origins: map[string]string{}}
	merged := &merge{entry: &entry}

	merged.add(Facts{
		ID: settings.ID, Endpoint: settings.Endpoint, Limits: settings.Limits, Capabilities: settings.Capabilities, Quota: settings.Quota,
	}, OriginConfig)

	question := Question{Name: name, Upstream: upstream, Model: settings.Model}
	notes := resolver.ask(ctx, merged, question, RoleOwn)

	// Claude's price is the same at every provider, and neither Anthropic nor
	// Azure has a list to read it from.
	borrowed := entry.Public.Input == nil && settings.Price.Input == nil && !known.IsClaude(settings.Model)

	notes = append(notes, resolver.ask(ctx, merged, question, RoleReference)...)

	if borrowed && entry.Public.Input != nil {
		notes = append(notes, fmt.Sprintf("The upstream's own list has no price, so the one of %q is used. Compare it with your bill.", entry.Origins[FieldInput]))
	}

	merged.finish(upstream, settings)

	warnings := make([]Warning, 0, len(notes))
	for _, note := range notes {
		warnings = append(warnings, Warning{Upstream: name, Model: settings.Model, Message: note})
	}

	return entry, append(warnings, resolver.check(entry, upstream, settings)...)
}

// ask merges the answers of all sources with a role, and returns their notes.
func (resolver *Resolver) ask(ctx context.Context, merged *merge, question Question, role Role) []string {
	var notes []string

	for _, source := range resolver.sources {
		if source.Role(question.Upstream) != role {
			continue
		}

		question.ID = merged.entry.ID

		facts, lookupErr := source.Lookup(ctx, question)
		if lookupErr != nil {
			notes = append(notes, fmt.Sprintf("The source %q failed: %s", source.Name(), lookupErr.Error()))

			continue
		}

		// What a reference says about another provider's names, quotas and
		// dates doesn't apply here.
		if role == RoleReference {
			facts = Facts{Price: facts.Price, Limits: facts.Limits, Notes: facts.Notes}
		}

		merged.add(facts, source.Name())
		notes = append(notes, facts.Notes...)
	}

	return notes
}

// merge fills an entry. The first value for a field stays.
type merge struct {
	entry *Entry
}

func (merge *merge) add(facts Facts, origin string) {
	entry := merge.entry
	from := func(field string) string {
		if exact := facts.Origins[field]; exact != "" {
			return exact
		}

		return origin
	}

	merge.text(&entry.ID, facts.ID, FieldID, from)
	merge.text(&entry.Endpoint, facts.Endpoint, FieldEndpoint, from)
	merge.text(&entry.Retires, facts.Retires, FieldRetires, from)
	merge.number(&entry.Limits.ContextWindow, facts.Limits.ContextWindow, FieldContextWindow, from)
	merge.number(&entry.Limits.MaxOutput, facts.Limits.MaxOutput, FieldMaxOutput, from)
	merge.number(&entry.Quota.TokensPerMinute, facts.Quota.TokensPerMinute, FieldTokens, from)
	merge.number(&entry.Quota.OutputWeight, facts.Quota.OutputWeight, FieldOutputWeight, from)

	for _, ability := range []struct {
		field        string
		known, found **bool
	}{
		{FieldWebSearch, &entry.Capabilities.WebSearch, &facts.Capabilities.WebSearch},
		{FieldVision, &entry.Capabilities.Vision, &facts.Capabilities.Vision},
		{FieldPDF, &entry.Capabilities.PDF, &facts.Capabilities.PDF},
		{FieldTools, &entry.Capabilities.Tools, &facts.Capabilities.Tools},
		{FieldReasoning, &entry.Capabilities.Reasoning, &facts.Capabilities.Reasoning},
	} {
		if *ability.known == nil && *ability.found != nil {
			*ability.known = *ability.found
			entry.Origins[ability.field] = from(ability.field)
		}
	}

	if len(entry.Regions) == 0 && len(facts.Regions) > 0 {
		entry.Regions = facts.Regions
		entry.Origins[FieldRegions] = from(FieldRegions)
	}

	// Tiers belong to the rates they replace, so they come from the source
	// of the input price.
	if entry.Public.Input == nil && facts.Price.Input != nil && len(facts.Price.Tiers) > 0 {
		entry.Public.Tiers = facts.Price.Tiers
		entry.Origins[FieldTiers] = from(FieldTiers)
	}

	merge.rates(&entry.Public.Rates, facts.Price.Rates, from)
}

// finish adds what the gateway knows itself, and lays the configured price
// over the public one.
func (merge *merge) finish(upstream config.Upstream, settings config.UpstreamModel) {
	const documented = "documentation"

	entry := merge.entry

	if entry.ID == "" {
		entry.ID = settings.Model
		entry.Origins[FieldID] = "same as the model"
	}

	origin := documented
	if len(settings.Formats) > 0 {
		origin = OriginConfig
	}

	for _, format := range known.Formats(upstream, settings) {
		entry.Formats = append(entry.Formats, string(format))
		entry.Origins[FieldFormats] = origin
	}

	if search := known.Capabilities(upstream, settings).WebSearch; entry.Capabilities.WebSearch == nil && search != nil {
		entry.Capabilities.WebSearch = search
		entry.Origins[FieldWebSearch] = documented
	}

	if known.IsClaude(settings.Model) {
		merge.hourlyCache()
	}

	entry.Price = settings.Price
	if entry.Price.Free {
		return
	}

	if len(entry.Price.Tiers) == 0 {
		entry.Price.Tiers = entry.Public.Tiers
	} else {
		entry.Origins[FieldTiers] = OriginConfig
	}

	public := entry.Public.Rates
	for field, pair := range ratePairs(&entry.Price.Rates, &public) {
		if *pair[0] != nil {
			entry.Origins[field] = OriginConfig
		} else {
			*pair[0] = *pair[1]
		}
	}
}

// hourlyCache completes the price of Claude's one hour cache. It is twice the
// input price at every provider, and Vercel's list leaves it out.
// https://platform.claude.com/docs/en/about-claude/pricing
func (merge *merge) hourlyCache() {
	double := func(rates *config.Rates) bool {
		if rates.CacheWrite1h != nil || rates.Input == nil {
			return false
		}

		twice := 2 * *rates.Input
		rates.CacheWrite1h = &twice

		return true
	}

	public := &merge.entry.Public
	if double(&public.Rates) {
		merge.entry.Origins[FieldCacheWrite1h] = "twice the input price"
	}

	tiers := slices.Clone(public.Tiers)
	for index := range tiers {
		double(&tiers[index].Rates)
	}

	public.Tiers = tiers
}

func (merge *merge) rates(target *config.Rates, rates config.Rates, from func(string) string) {
	for field, pair := range ratePairs(target, &rates) {
		if *pair[0] == nil && *pair[1] != nil {
			*pair[0] = *pair[1]
			merge.entry.Origins[field] = from(field)
		}
	}
}

func (merge *merge) text(target *string, value, field string, from func(string) string) {
	if *target == "" && value != "" {
		*target = value
		merge.entry.Origins[field] = from(field)
	}
}

func (merge *merge) number(target *int64, value int64, field string, from func(string) string) {
	if *target == 0 && value != 0 {
		*target = value
		merge.entry.Origins[field] = from(field)
	}
}

// ratePairs returns the rates of both by the name of the field.
func ratePairs(one, other *config.Rates) map[string][2]**float64 {
	return map[string][2]**float64{
		FieldInput:        {&one.Input, &other.Input},
		FieldOutput:       {&one.Output, &other.Output},
		FieldCacheRead:    {&one.CacheRead, &other.CacheRead},
		FieldCacheWrite:   {&one.CacheWrite, &other.CacheWrite},
		FieldCacheWrite1h: {&one.CacheWrite1h, &other.CacheWrite1h},
	}
}
