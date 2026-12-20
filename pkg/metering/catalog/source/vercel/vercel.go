// Package vercel reads the public model list of the Vercel AI Gateway. It is
// Vercel's own price list, and the reference for providers that publish none.
//
// https://vercel.com/docs/ai-gateway/models-and-providers
package vercel

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/credential/rest"
	"github.com/spechtlabs/ai-gateway/pkg/metering/catalog"
	"github.com/spechtlabs/ai-gateway/pkg/metering/catalog/known"
)

// modelsURL needs no login.
const modelsURL = "https://ai-gateway.vercel.sh/v1/models"

// The tags Vercel puts on a model for what it can do. `web-search` marks
// models whose provider runs web searches.
const (
	tagWebSearch = "web-search"
	tagReasoning = "reasoning"
	tagVision    = "vision"
	tagToolUse   = "tool-use"
)

// tier is a rate from an input size on.
type tier struct {
	Cost string `json:"cost"`
	Min  int64  `json:"min"`
}

// pricing holds US dollars per token as text. A list that is there replaces
// the plain rate next to it.
type pricing struct {
	Input           string `json:"input"`
	Output          string `json:"output"`
	CacheRead       string `json:"input_cache_read"`
	CacheWrite      string `json:"input_cache_write"`
	InputTiers      []tier `json:"input_tiers"`
	OutputTiers     []tier `json:"output_tiers"`
	CacheReadTiers  []tier `json:"input_cache_read_tiers"`
	CacheWriteTiers []tier `json:"input_cache_write_tiers"`
}

type model struct {
	ID            string   `json:"id"`
	ContextWindow int64    `json:"context_window"`
	MaxTokens     int64    `json:"max_tokens"`
	Tags          []string `json:"tags"`
	Pricing       pricing  `json:"-"`

	// DeprecatedAt is in seconds or a date, so it is decoded later.
	DeprecatedAt json.RawMessage `json:"deprecated_at"`

	// RawPricing has other shapes for models that aren't billed by token.
	RawPricing json.RawMessage `json:"pricing"`

	regional map[string]pricing
}

// Source reads the list once and keeps it.
type Source struct {
	url  string
	rest *rest.Client

	mutex  sync.Mutex
	models map[string]model
}

var _ catalog.Source = (*Source)(nil)

// Option configures a Source.
type Option func(*Source)

// WithURL replaces the public address of the list.
func WithURL(address string) Option {
	return func(source *Source) { source.url = address }
}

// New returns a source.
func New(options ...Option) *Source {
	source := &Source{url: modelsURL, rest: rest.New()}
	for _, option := range options {
		option(source)
	}

	return source
}

// Name implements catalog.Source.
func (source *Source) Name() string { return "vercel" }

// Role implements catalog.Source.
func (source *Source) Role(upstream config.Upstream) catalog.Role {
	if upstream.Type == config.UpstreamVercel {
		return catalog.RoleOwn
	}

	return catalog.RoleReference
}

// Lookup implements catalog.Source.
func (source *Source) Lookup(ctx context.Context, question catalog.Question) (catalog.Facts, humane.Error) {
	models, listErr := source.list(ctx)
	if listErr != nil {
		return catalog.Facts{}, listErr
	}

	// The ID at another provider can be a free deployment name, so only
	// Vercel's own one is looked up.
	name := question.Model
	if question.Upstream.Type == config.UpstreamVercel {
		name = cmp.Or(question.ID, question.Model)
	}

	found, exists := models[known.Key(name)]
	if !exists {
		return catalog.Facts{}, nil
	}

	// Vercel tags what a model can do, so a tag that is missing from a
	// model with tags means that it can't. A model without any tags says
	// nothing.
	searches := slices.Contains(found.Tags, tagWebSearch)
	abilities := config.Capabilities{WebSearch: &searches}

	if len(found.Tags) > 0 {
		reasons, sees, calls := slices.Contains(found.Tags, tagReasoning), slices.Contains(found.Tags, tagVision), slices.Contains(found.Tags, tagToolUse)
		abilities.Reasoning, abilities.Vision, abilities.Tools = &reasons, &sees, &calls
	}

	return catalog.Facts{
		ID: found.ID, Price: source.price(found, question),
		Limits:       config.Limits{ContextWindow: found.ContextWindow, MaxOutput: found.MaxTokens},
		Capabilities: abilities, Retires: date(found.DeprecatedAt),
	}, nil
}

// price uses the regional rates for an upstream that is bound to a region.
func (source *Source) price(found model, question catalog.Question) config.Price {
	for _, scope := range []string{known.Scope(question.ID), question.Upstream.ProfileScope, question.Upstream.Residency} {
		if regional, exists := found.regional[scope]; exists {
			return convert(regional)
		}
	}

	return convert(found.Pricing)
}

func (source *Source) list(ctx context.Context) (map[string]model, humane.Error) {
	source.mutex.Lock()
	defer source.mutex.Unlock()

	if source.models != nil {
		return source.models, nil
	}

	var answer struct {
		Data []model `json:"data"`
	}
	if askErr := source.rest.JSON(ctx, rest.Request{URL: source.url}, &answer); askErr != nil {
		return nil, humane.Wrap(askErr, "Vercel's model list can't be read.", "Try again later.")
	}

	models := map[string]model{}

	for _, entry := range answer.Data {
		var regional struct {
			Regional map[string]pricing `json:"regional"`
		}

		// A model with another kind of price has no rates per token.
		if json.Unmarshal(entry.RawPricing, &entry.Pricing) != nil || json.Unmarshal(entry.RawPricing, &regional) != nil {
			entry.Pricing = pricing{}
		}

		entry.regional = regional.Regional

		// Two vendors can have models with the same name. The shorter ID
		// is no better, so neither is used by name.
		key := known.Key(entry.ID)
		if _, twice := models[key]; twice {
			entry = model{ID: entry.ID}
		}

		models[key] = entry
	}

	source.models = models

	return models, nil
}

func convert(from pricing) config.Price {
	price := config.Price{
		Input: catalog.PerMillion(from.Input, 1), Output: catalog.PerMillion(from.Output, 1),
		CacheRead: catalog.PerMillion(from.CacheRead, 1), CacheWrite: catalog.PerMillion(from.CacheWrite, 1),
	}

	var starts []int64

	for _, tiers := range [][]tier{from.InputTiers, from.OutputTiers, from.CacheReadTiers, from.CacheWriteTiers} {
		for _, tier := range tiers {
			if tier.Min > 0 && !slices.Contains(starts, tier.Min) {
				starts = append(starts, tier.Min)
			}
		}
	}

	slices.Sort(starts)

	for _, start := range starts {
		price.Tiers = append(price.Tiers, config.Tier{AboveInputTokens: start - 1,
			Input: at(from.InputTiers, start, price.Input), Output: at(from.OutputTiers, start, price.Output),
			CacheRead: at(from.CacheReadTiers, start, price.CacheRead), CacheWrite: at(from.CacheWriteTiers, start, price.CacheWrite),
		})
	}

	return price
}

// at returns the rate that applies at an input size. A rate without tiers
// stays the same.
func at(tiers []tier, size int64, base *float64) *float64 {
	rate := base
	reached := int64(-1)

	for _, candidate := range tiers {
		if candidate.Min <= size && candidate.Min > reached {
			rate = catalog.PerMillion(candidate.Cost, 1)
			reached = candidate.Min
		}
	}

	return rate
}

func date(raw json.RawMessage) string {
	var seconds int64
	if json.Unmarshal(raw, &seconds) == nil && seconds > 0 {
		return time.Unix(seconds, 0).UTC().Format(time.DateOnly)
	}

	var text string
	if json.Unmarshal(raw, &text) != nil {
		return ""
	}

	day, _, _ := strings.Cut(text, "T")
	if _, parseErr := time.Parse(time.DateOnly, day); parseErr != nil {
		return ""
	}

	return day
}
