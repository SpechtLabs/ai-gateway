// Package cost turns token counts into money.
//
// Money is a whole number of millionths of a US dollar. Floats would add up
// to slightly different totals in different orders.
package cost

import (
	"math"

	"github.com/spechtlabs/ai-gateway/pkg/config"
)

const (
	// Dollar is one US dollar in Micros.
	Dollar Micros = 1_000_000

	// perMillion is the number of tokens prices refer to.
	perMillion = 1_000_000

	// perSearch is what Anthropic and OpenAI charge for a web search: 10
	// dollars for a thousand.
	perSearch = Dollar / 100

	// bytesPerToken is a rough average for English text and code.
	bytesPerToken = 4

	// estimatedOutput is the output assumed for a request that was lost
	// before its usage was known. Most agent turns are shorter.
	estimatedOutput = 1000
)

// Micros is an amount of money in millionths of a US dollar.
type Micros int64

// Dollars converts the amount for display. Never calculate with the result.
func (micros Micros) Dollars() float64 {
	return float64(micros) / float64(Dollar)
}

// Usage counts the tokens of one request. The fields don't overlap.
type Usage struct {
	// Input is new input, neither read from nor written to a cache.
	Input int64 `json:"input"`

	// Output includes reasoning.
	Output int64 `json:"output"`

	// CacheRead is input read from the cache.
	CacheRead int64 `json:"cacheRead"`

	// CacheWrite is input written to the five minute cache.
	CacheWrite int64 `json:"cacheWrite"`

	// CacheWrite1h is input written to the one hour cache.
	CacheWrite1h int64 `json:"cacheWrite1h"`

	// WebSearches counts the searches the provider ran.
	WebSearches int64 `json:"webSearches,omitempty"`
}

// TotalInput is everything the model read.
func (usage Usage) TotalInput() int64 {
	return usage.Input + usage.CacheRead + usage.CacheWrite + usage.CacheWrite1h
}

// rates are Micros per million tokens.
type rates struct {
	input, output, cacheRead, cacheWrite, cacheWrite1h int64
}

// tier holds the rates above an input size.
type tier struct {
	above int64
	rates rates
}

// Price calculates what a model costs at an upstream.
type Price struct {
	base  rates
	tiers []tier
}

// NewPrice converts a validated price from the configuration.
func NewPrice(configured config.Price) Price {
	price := Price{base: newRates(configured.Rates)}
	for _, configuredTier := range configured.Tiers {
		price.tiers = append(price.tiers, tier{above: configuredTier.AboveInputTokens, rates: newRates(configuredTier.Rates)})
	}

	return price
}

// PerMillion returns the base rates in US dollars for a million tokens:
// input, output, cached input and cache writes. It is for display only.
func (price Price) PerMillion() (float64, float64, float64, float64) {
	each := func(micros int64) float64 { return float64(micros) / float64(Dollar) }

	return each(price.base.input), each(price.base.output), each(price.base.cacheRead), each(price.base.cacheWrite)
}

// Listed is a set of rates in US dollars for one token, for display only.
type Listed struct {
	// AboveInputTokens is the input size above which the rates apply. It
	// is 0 for the base rates.
	AboveInputTokens int64

	// Input, Output, CacheRead, CacheWrite and CacheWrite1h are the rates.
	Input, Output, CacheRead, CacheWrite, CacheWrite1h float64
}

// Listing returns the base rates and the rates of every tier, for one
// token each.
func (price Price) Listing() (Listed, []Listed) {
	each := func(above int64, rates rates) Listed {
		one := func(micros int64) float64 { return float64(micros) / (float64(Dollar) * perMillion) }

		return Listed{
			AboveInputTokens: above, Input: one(rates.input), Output: one(rates.output),
			CacheRead: one(rates.cacheRead), CacheWrite: one(rates.cacheWrite), CacheWrite1h: one(rates.cacheWrite1h),
		}
	}

	tiers := make([]Listed, 0, len(price.tiers))
	for _, tier := range price.tiers {
		tiers = append(tiers, each(tier.above, tier.rates))
	}

	return each(0, price.base), tiers
}

func newRates(configured config.Rates) rates {
	return rates{
		input:        toMicros(configured.Input),
		output:       toMicros(configured.Output),
		cacheRead:    toMicros(orInput(configured.CacheRead, configured)),
		cacheWrite:   toMicros(orInput(configured.CacheWrite, configured)),
		cacheWrite1h: toMicros(orInput(configured.CacheWrite1h, configured)),
	}
}

// orInput charges cached input like new input where the provider has no
// price for it. That can only be too much.
func orInput(rate *float64, configured config.Rates) *float64 {
	if rate == nil {
		return configured.Input
	}

	return rate
}

func toMicros(dollars *float64) int64 {
	if dollars == nil {
		return 0
	}

	return int64(math.Round(*dollars * float64(Dollar)))
}

// Of returns the cost of the usage, rounded up to the next millionth.
func (price Price) Of(usage Usage) Micros {
	applied := price.base
	reached := int64(0)

	for _, candidate := range price.tiers {
		if usage.TotalInput() > candidate.above && candidate.above > reached {
			applied = candidate.rates
			reached = candidate.above
		}
	}

	total := usage.Input*applied.input +
		usage.Output*applied.output +
		usage.CacheRead*applied.cacheRead +
		usage.CacheWrite*applied.cacheWrite +
		usage.CacheWrite1h*applied.cacheWrite1h

	return Micros((total+perMillion-1)/perMillion) + Micros(usage.WebSearches)*perSearch
}

// Estimate guesses the cost of a request from the size of its body. It is
// charged only when the replica dies before it learns the real usage.
func (price Price) Estimate(bodyBytes int) Micros {
	return price.Of(Usage{Input: int64(bodyBytes) / bytesPerToken, Output: estimatedOutput})
}

// TokensOf guesses the number of tokens in some text by its length.
func TokensOf(bytes int64) int64 {
	return (bytes + bytesPerToken - 1) / bytesPerToken
}
