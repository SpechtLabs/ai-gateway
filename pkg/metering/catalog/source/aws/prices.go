package aws

import (
	"context"
	"fmt"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/credential/rest"
	"github.com/spechtlabs/ai-gateway/pkg/metering/catalog"
	"github.com/spechtlabs/ai-gateway/pkg/metering/catalog/meters"
)

// priceURL needs no login.
// https://docs.aws.amazon.com/awsaccountbilling/latest/aboutv2/using-the-aws-price-list-bulk-api.html
const priceURL = "https://pricing.us-east-1.amazonaws.com"

// files are the two lists with models. Claude and GPT are sold through the
// marketplace and have their own file. In each expression the groups are the
// kind of token, the life of a cache write, a long input and the global
// scope. Other service tiers, such as batch, don't match.
var files = []struct {
	name  string
	usage *regexp.Regexp
}{
	{
		name:  "AmazonBedrockFoundationModels",
		usage: regexp.MustCompile(`^[A-Z0-9]+-MP:[A-Z0-9]+_(input|output|cache_read|cache_write)_tokens(_30m|_1h)?(_long_ctx)?(_global)?_standard-Units$`),
	},
	{
		name:  "AmazonBedrock",
		usage: regexp.MustCompile(`^[A-Z0-9]+-[a-z0-9.-]+?-(?:mantle-)?(input|output|cache-read|cache-write)-tokens(-30m|-1h)?(-long-ctx)?(-global)?(?:-standard)?$`),
	},
}

// priceFile is the part of the price list that is used.
type priceFile struct {
	Products map[string]struct {
		Attributes struct {
			Model     string `json:"model"`
			UsageType string `json:"usagetype"`
		} `json:"attributes"`
	} `json:"products"`
	Terms struct {
		OnDemand map[string]map[string]struct {
			Dimensions map[string]struct {
				Unit  string `json:"unit"`
				Price struct {
					USD string `json:"USD"`
				} `json:"pricePerUnit"`
			} `json:"priceDimensions"`
		} `json:"OnDemand"`
	} `json:"terms"`
}

// table returns the prices in a region.
func (source *Source) table(ctx context.Context, region string) (*meters.Table, humane.Error) {
	source.mutex.Lock()
	defer source.mutex.Unlock()

	if table, exists := source.tables[region]; exists {
		return table, nil
	}

	table := meters.NewTable()

	for _, file := range files {
		var content priceFile

		address := fmt.Sprintf("%s/offers/v1.0/aws/%s/current/%s/index.json", source.priceURL, file.name, url.PathEscape(region))
		if askErr := source.prices.JSON(ctx, rest.Request{URL: address}, &content); askErr != nil {
			return nil, humane.Wrap(askErr, fmt.Sprintf("AWS's price list for %q can't be read.", region), "Check the upstream's `region`.")
		}

		content.fill(table, file.usage)
	}

	source.tables[region] = table

	return table, nil
}

func (file priceFile) fill(table *meters.Table, usage *regexp.Regexp) {
	for _, sku := range slices.Sorted(maps.Keys(file.Products)) {
		product := file.Products[sku].Attributes

		parts := usage.FindStringSubmatch(product.UsageType)
		if parts == nil || product.Model == "" {
			continue
		}

		meter := meters.Meter{Model: product.Model, Scope: meters.ScopeRegion, Long: parts[3] != "", Kind: kind(parts[1], parts[2])}
		if parts[4] != "" {
			meter.Scope = meters.ScopeGlobal
		}

		for _, term := range file.Terms.OnDemand[sku] {
			for _, dimension := range term.Dimensions {
				table.Add(meter, catalog.PerMillion(dimension.Price.USD, tokens(dimension.Unit)))
			}
		}
	}
}

// kind names the kind of token. GPT's cache lives for 30 minutes and has one
// price for writes, which is what `cacheWrite` means for it.
func kind(tokens, life string) meters.Kind {
	switch strings.ReplaceAll(tokens, "-", "_") {
	case "input":
		return meters.KindInput
	case "output":
		return meters.KindOutput
	case "cache_read":
		return meters.KindCacheRead
	default:
		if strings.HasSuffix(life, "1h") {
			return meters.KindCacheWrite1h
		}

		return meters.KindCacheWrite
	}
}

// tokens returns how many tokens a unit has. Units that are not tokens give
// 0, which makes the price invalid.
func tokens(unit string) int64 {
	switch unit {
	case "1K tokens":
		return 1_000
	case "1M tokens":
		return 1_000_000
	default:
		return 0
	}
}
