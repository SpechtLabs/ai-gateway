package azure

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/credential/rest"
	"github.com/spechtlabs/ai-gateway/pkg/metering/catalog"
	"github.com/spechtlabs/ai-gateway/pkg/metering/catalog/meters"
)

const (
	// pricesURL needs no login.
	// https://learn.microsoft.com/en-us/rest/api/cost-management/retail-prices/azure-retail-prices
	pricesURL = "https://prices.azure.com"

	pricesPath = "/api/retail/prices"

	// serviceName is how the list calls everything on Foundry.
	serviceName = "Foundry Models"

	// maxPages bounds every list.
	maxPages = 50
)

// decisionInput is the only row of Decision 1, which is billed by input
// alone.
const decisionInput = "Microsoft Decision 1 1M Tokens"

// pricePage is one page of the list.
type pricePage struct {
	Items []struct {
		Product string      `json:"productName"`
		Meter   string      `json:"meterName"`
		Price   json.Number `json:"retailPrice"`
		Unit    string      `json:"unitOfMeasure"`
		Type    string      `json:"type"`
	} `json:"Items"`
	Next string `json:"NextPageLink"`
}

func (page pricePage) fill(table *meters.Table) {
	for _, item := range page.Items {
		meter, understood := parse(item.Product, item.Meter)
		if item.Meter == decisionInput {
			meter, understood = meters.Meter{Model: "decision-1", Scope: meters.ScopeGlobal, Kind: meters.KindInput}, true
		}

		// Other types are reservations and prices for development.
		if understood && item.Type == "Consumption" {
			table.Add(meter, catalog.PerMillion(item.Price.String(), tokens(item.Unit)))
		}
	}
}

// table returns the prices in a region.
func (source *Source) table(ctx context.Context, region string) (*meters.Table, humane.Error) {
	source.mutex.Lock()
	defer source.mutex.Unlock()

	if table, exists := source.tables[region]; exists {
		return table, nil
	}

	filter := fmt.Sprintf("serviceName eq '%s' and armRegionName eq '%s'", serviceName, strings.ReplaceAll(region, "'", "''"))
	address := source.pricesURL + pricesPath + "?" + url.Values{"$filter": {filter}}.Encode()
	table := meters.NewTable()

	for range maxPages {
		var page pricePage

		if askErr := source.rest.JSON(ctx, rest.Request{URL: address}, &page); askErr != nil {
			return nil, humane.Wrap(askErr, fmt.Sprintf("Azure's price list for %q can't be read.", region), "Try again later.")
		}

		page.fill(table)

		if page.Next == "" {
			source.tables[region] = table

			return table, nil
		}

		// The link names another port, so only its query is used.
		next, parseErr := url.Parse(page.Next)
		if parseErr != nil {
			return nil, humane.New("Azure's price list continues at an unreadable address.", "Report this as a bug.")
		}

		address = source.pricesURL + pricesPath + "?" + next.Query().Encode()
	}

	return nil, humane.New("Azure's price list doesn't end.", "Report this as a bug.")
}

// tokens returns how many tokens a unit has. Other units give 0, which makes
// the price invalid.
func tokens(unit string) int64 {
	switch unit {
	case "1K":
		return 1_000
	case "1M":
		return 1_000_000
	default:
		return 0
	}
}
