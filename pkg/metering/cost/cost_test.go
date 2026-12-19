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
