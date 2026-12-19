// Package meters collects price lists that have one row per kind of token,
// as those of AWS and Azure, and puts the prices of a model together again.
package meters

import (
	"fmt"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/metering/catalog/known"
)

// Kind is a kind of token.
type Kind string

// The kinds.
const (
	KindInput        Kind = "input"
	KindOutput       Kind = "output"
	KindCacheRead    Kind = "cache read"
	KindCacheWrite   Kind = "cache write"
	KindCacheWrite1h Kind = "one hour cache write"
)

// Scope is where a request may run, which changes the price.
type Scope string

// The scopes.
const (
	// ScopeGlobal means anywhere.
	ScopeGlobal Scope = "global"

	// ScopeZone means a group of regions, such as the EU.
	ScopeZone Scope = "zone"

	// ScopeRegion means a single region.
	ScopeRegion Scope = "region"
)

// Meter is what one row of a price list counts.
type Meter struct {
	// Model is the model in any spelling.
	Model string

	// Scope is where the request runs.
	Scope Scope

	// Long is set for the rates of a long input.
	Long bool

	// Kind is the kind of token.
	Kind Kind
}

// cell holds the rate of a meter. Two rows with different rates make it
// unusable, because nothing says which one applies.
type cell struct {
	rate     float64
	conflict bool
}

// Table is a price list.
type Table struct {
	cells map[Meter]cell
}

// NewTable returns an empty price list.
func NewTable() *Table {
	return &Table{cells: map[Meter]cell{}}
}

// Add enters a row. A missing rate is ignored.
func (table *Table) Add(meter Meter, rate *float64) {
	if rate == nil {
		return
	}

	meter.Model = known.Key(meter.Model)

	existing, exists := table.cells[meter]
	table.cells[meter] = cell{rate: *rate, conflict: existing.conflict || (exists && existing.rate != *rate)}
}

// Price returns the rates of a model, and what is wrong with them.
func (table *Table) Price(model string, scope Scope) (config.Price, []string) {
	base, notes := table.rates(Meter{Model: model, Scope: scope})
	long, longNotes := table.rates(Meter{Model: model, Scope: scope, Long: true})
	price := config.Price{Rates: base}
	notes = append(notes, longNotes...)

	if long == (config.Rates{}) {
		return price, notes
	}

	above := known.LongContext(model)
	if above == 0 {
		return price, append(notes, "The price list has higher rates for long inputs, but doesn't say from which size on. Add `price.tiers` to the configuration.")
	}

	price.Tiers = []config.Tier{{Rates: long, AboveInputTokens: above}}

	return price, notes
}

func (table *Table) rates(meter Meter) (config.Rates, []string) {
	var (
		rates config.Rates
		notes []string
	)

	meter.Model = known.Key(meter.Model)

	targets := []struct {
		kind Kind
		rate **float64
	}{
		{KindInput, &rates.Input},
		{KindOutput, &rates.Output},
		{KindCacheRead, &rates.CacheRead},
		{KindCacheWrite, &rates.CacheWrite},
		{KindCacheWrite1h, &rates.CacheWrite1h},
	}

	for _, target := range targets {
		meter.Kind = target.kind

		found, exists := table.cells[meter]
		if found.conflict {
			notes = append(notes, fmt.Sprintf("The price list has several prices for %s. Set the one you pay in the configuration.", target.kind))
		} else if exists {
			*target.rate = &found.rate
		}
	}

	return rates, notes
}
