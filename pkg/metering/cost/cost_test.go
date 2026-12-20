package cost_test

import (
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/metering/cost"
)

func rates(input, output, cacheRead, cacheWrite, cacheWrite1h float64) config.Rates {
	return config.Rates{Input: &input, Output: &output, CacheRead: &cacheRead, CacheWrite: &cacheWrite, CacheWrite1h: &cacheWrite1h}
}

func TestOf(t *testing.T) {
	t.Parallel()

	price := cost.NewPrice(config.Price{
		Rates: rates(0.1, 0.5, 0.01, 0.125, 0.2),
		Tiers: []config.Tier{{AboveInputTokens: 100_000, Rates: rates(0.5, 2.5, 0.05, 0.625, 1)}},
	})

	cases := []struct {
		name  string
		usage cost.Usage
		want  cost.Micros
	}{
		{name: "nothing", want: 0},
		{name: "every kind", usage: cost.Usage{Input: 10_000, Output: 10_000, CacheRead: 10_000, CacheWrite: 10_000, CacheWrite1h: 10_000}, want: 1000 + 5000 + 100 + 1250 + 2000},
		{name: "rounds up", usage: cost.Usage{CacheRead: 1}, want: 1},
		{name: "at the tier", usage: cost.Usage{Input: 100_000}, want: 10_000},
		{name: "cached input counts for the tier", usage: cost.Usage{Input: 1, CacheRead: 100_000}, want: 5001},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := price.Of(tc.usage); got != tc.want {
				t.Errorf("cost = %d, want %d", got, tc.want)
			}
		})
	}
}

// TestTiers pins the long-context prices at their limits. A tier starts
// after its limit, so a request of exactly that size still pays the base
// rates, and one token more moves the whole request to the tier. The size is
// everything the model read: new input, cache reads and cache writes, each
// counted once. Output never counts.
func TestTiers(t *testing.T) {
	t.Parallel()

	// The tiers are listed from large to small, because their order in the
	// configuration must not matter.
	price := cost.NewPrice(config.Price{
		Rates: rates(1, 5, 0.1, 1.25, 2),
		Tiers: []config.Tier{
			{AboveInputTokens: 1_000_000, Rates: rates(4, 20, 0.4, 5, 8)},
			{AboveInputTokens: 200_000, Rates: rates(2, 10, 0.2, 2.5, 4)},
		},
	})

	cases := []struct {
		name  string
		usage cost.Usage
		want  cost.Micros
	}{
		{name: "one below the limit", usage: cost.Usage{Input: 199_999}, want: 199_999},
		{name: "at the limit", usage: cost.Usage{Input: 200_000}, want: 200_000},
		{name: "one above the limit", usage: cost.Usage{Input: 200_001}, want: 400_002},
		{name: "output at the limit", usage: cost.Usage{Input: 200_000, Output: 1000}, want: 200_000 + 5000},
		{name: "output above the limit", usage: cost.Usage{Input: 200_001, Output: 1000}, want: 400_002 + 10_000},
		{name: "output alone never reaches a tier", usage: cost.Usage{Input: 1, Output: 2_000_000}, want: 1 + 10_000_000},
		{name: "cache reads alone at the limit", usage: cost.Usage{CacheRead: 200_000}, want: 20_000},
		{name: "cache reads alone above the limit", usage: cost.Usage{CacheRead: 200_010}, want: 40_002},
		{name: "input and cache reads at the limit", usage: cost.Usage{Input: 100_000, CacheRead: 100_000}, want: 100_000 + 10_000},
		{name: "input and cache reads above the limit", usage: cost.Usage{Input: 100_001, CacheRead: 100_000}, want: 200_002 + 20_000},
		{name: "cache writes at the limit", usage: cost.Usage{CacheWrite: 100_000, CacheWrite1h: 100_000}, want: 125_000 + 200_000},
		{name: "cache writes above the limit", usage: cost.Usage{CacheWrite: 100_000, CacheWrite1h: 100_001}, want: 250_000 + 400_004},
		{name: "at the second limit", usage: cost.Usage{Input: 1_000_000}, want: 2_000_000},
		{name: "one above the second limit", usage: cost.Usage{Input: 1_000_001}, want: 4_000_004},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := price.Of(tc.usage); got != tc.want {
				t.Errorf("cost = %d, want %d", got, tc.want)
			}
		})
	}
}

// TestTotalInput checks that the size of a request counts every kind of
// input once. A provider that reports cache reads inside its input count is
// split before it gets here, so the fields never overlap.
func TestTotalInput(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name  string
		usage cost.Usage
		want  int64
	}{
		{name: "nothing", want: 0},
		{name: "new input", usage: cost.Usage{Input: 7}, want: 7},
		{name: "cache reads", usage: cost.Usage{CacheRead: 7}, want: 7},
		{name: "every kind", usage: cost.Usage{Input: 1, CacheRead: 20, CacheWrite: 300, CacheWrite1h: 4000, Output: 50_000, WebSearches: 2}, want: 4321},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := tc.usage.TotalInput(); got != tc.want {
				t.Errorf("total input = %d, want %d", got, tc.want)
			}
		})
	}
}
