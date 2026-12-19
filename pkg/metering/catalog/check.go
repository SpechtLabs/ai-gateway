package catalog

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/metering/catalog/known"
)

// retireNotice is how long before its end a model gets a warning.
const retireNotice = 60 * 24 * time.Hour

// RegionGlobal in Entry.Regions means that a request can run anywhere.
const RegionGlobal = "global"

// euRegions are the regions of AWS and Azure inside the European Union. AWS
// names some others `eu-`, such as London and Zurich, so the prefix proves
// nothing.
// https://docs.aws.amazon.com/global-infrastructure/latest/regions/aws-regions.html
// https://learn.microsoft.com/en-us/azure/reliability/regions-list
var euRegions = []string{
	"eu-central-1", "eu-north-1", "eu-south-1", "eu-south-2", "eu-west-1", "eu-west-3", "eusc-de-east-1",
	"austriaeast", "belgiumcentral", "denmarkeast", "francecentral", "francesouth", "germanynorth", "germanywestcentral",
	"italynorth", "northeurope", "polandcentral", "spaincentral", "swedencentral", "swedensouth", "westeurope",
	// The whole EU Data Zone of Azure.
	"eu",
}

// OutsideEU returns the regions that are not inside the European Union.
func OutsideEU(regions []string) []string {
	var outside []string

	for _, region := range regions {
		if !slices.Contains(euRegions, region) {
			outside = append(outside, region)
		}
	}

	return outside
}

func (resolver *Resolver) check(entry Entry, upstream config.Upstream, settings config.UpstreamModel) []Warning {
	var warnings []Warning

	add := func(blocking bool, format string, arguments ...any) {
		warnings = append(warnings, Warning{Upstream: entry.Upstream, Model: entry.Model, Message: fmt.Sprintf(format, arguments...), Blocking: blocking})
	}

	if missing := missingRates(entry); len(missing) > 0 {
		add(true, "No source has a price for %s. Set it in the configuration. The gateway never assumes 0.", strings.Join(missing, ", "))
	}

	if !entry.Price.Free && entry.Price.CacheRead == nil && !known.IsClaude(entry.Model) {
		add(false, "No source has a price for cached input, so it costs as much as new input.")
	}

	if len(settings.Price.Tiers) == 0 && settings.Price.Input != nil && len(entry.Price.Tiers) > 0 {
		add(false, "The configured price has no tiers, so requests above %d input tokens cost the public rates.", entry.Price.Tiers[0].AboveInputTokens)
	}

	if upstream.Type == config.UpstreamBedrock {
		checkBedrock(entry, upstream, add)
	}

	checkResidency(entry, upstream.Residency, add)

	if retires, parseErr := time.Parse(time.DateOnly, entry.Retires); parseErr == nil && retires.Sub(resolver.clock()) < retireNotice {
		add(false, "The provider may switch the model off from %s on. Plan its successor.", entry.Retires)
	}

	return warnings
}

type report func(blocking bool, format string, arguments ...any)

func checkBedrock(entry Entry, upstream config.Upstream, add report) {
	// https://docs.aws.amazon.com/bedrock/latest/userguide/inference-responses-api.html
	if strings.Contains(entry.ID, ":application-inference-profile/") && entry.Endpoint != known.EndpointMantle && slices.Contains(entry.Formats, "responses") {
		add(true, "Bedrock's Responses API refuses application inference profiles. Use a system profile, such as `global.openai.gpt-6.1-sol`.")
	}

	if upstream.Quota.Source == "" {
		return
	}

	if entry.Quota.OutputWeight == 0 {
		add(true, "The weight of output tokens is unknown. Set `quota.outputWeight` from AWS's model card.")
	}

	if entry.Quota.TokensPerMinute == 0 {
		add(false, "The size of the quota is unknown, so routing by quota doesn't apply. Set `quota.tokensPerMinute`.")
	}
}

func checkResidency(entry Entry, residency string, add report) {
	if residency != "eu" {
		return
	}

	outside := OutsideEU(entry.Regions)

	switch {
	case len(entry.Regions) == 0:
		add(true, "The upstream is marked `residency: eu`, but the provider doesn't say where %q runs.", entry.ID)
	case len(outside) > 0:
		add(true, "The upstream is marked `residency: eu`, but %q can run in %s.", entry.ID, strings.Join(outside, ", "))
	}
}

// missingRates follows the rule of config.Validate: only Claude charges for
// writing to the cache.
func missingRates(entry Entry) []string {
	if entry.Price.Free {
		return nil
	}

	missing := missingIn(entry.Price.Rates, entry.Model, "")
	for _, tier := range entry.Price.Tiers {
		missing = append(missing, missingIn(tier.Rates, entry.Model, fmt.Sprintf(" above %d tokens", tier.AboveInputTokens))...)
	}

	return missing
}

func missingIn(rates config.Rates, model, where string) []string {
	needed := []string{FieldInput, FieldOutput}
	if known.IsClaude(model) {
		needed = append(needed, FieldCacheRead, FieldCacheWrite, FieldCacheWrite1h)
	}

	pairs := ratePairs(&rates, &rates)

	var missing []string

	for _, field := range needed {
		if *pairs[field][0] == nil {
			missing = append(missing, field+where)
		}
	}

	return missing
}
