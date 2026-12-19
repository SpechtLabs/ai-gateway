package azure

import (
	"regexp"
	"strings"

	"github.com/spechtlabs/ai-gateway/pkg/metering/catalog/meters"
)

// The meanings of the words in a row's name.
const (
	wordInput  = "input"
	wordOutput = "output"
	wordCached = "cached"
	wordWrite  = "write"
	wordGlobal = "global"
	wordZone   = "zone"
	wordRegion = "region"
	wordLong   = "long"
	wordSkip   = "skip"
)

// brands are the products of the price list that leave the brand out of a
// row's name.
var brands = map[string]string{
	"Azure OpenAI GPT5":         "gpt-",
	"Azure OpenAI GPT6":         "gpt-",
	"Azure Deepseek Models":     "deepseek-",
	"Azure Grok Models":         "grok-",
	"Azure Kimi":                "",
	"Azure Baseten Models":      "",
	"Azure Fireworks Models":    "",
	"Microsoft Decision Models": "",
}

// words are the abbreviations in the names. Azure spells most of them in
// several ways, even for one model.
var words = map[string]string{
	"inp": wordInput, "in": wordInput, "input": wordInput,
	"opt": wordOutput, "outp": wordOutput, "out": wordOutput, "output": wordOutput,
	"cd": wordCached, "ch": wordCached, "cache": wordCached, "cached": wordCached,
	"wr": wordWrite,
	"gl": wordGlobal, "glbl": wordGlobal, "global": wordGlobal,
	"dz": wordZone, "dzone": wordZone, "regnl": wordRegion, "regional": wordRegion,
	"longco": wordLong, "loco": wordLong, "l": wordLong,
	"shortco": "", "shco": "", "std": "", "us": "", "-": "", "1m": "", "tokens": "", "fw": "",
	// Other service tiers and caches with another life have other prices.
	"batch": wordSkip, "flex": wordSkip, "fl": wordSkip, "pp": wordSkip, "priority": wordSkip, "prty": wordSkip, "12hr": wordSkip, "24hr": wordSkip, "ft": wordSkip,
	"provisioned": wordSkip, "hosting": wordSkip, "unit": wordSkip, "aud": wordSkip, "img": wordSkip, "audio": wordSkip, "image": wordSkip,
}

var (
	// gpt matches `6.1-sol`, `61sol` and `6 astra`.
	gpt = regexp.MustCompile(`^(\d)\.?(\d)?[ -]?(astra|luna|sol|terra)$`)

	// glued matches `flash1017` and `v4.1flash`.
	gluedAfter  = regexp.MustCompile(`(flash|pro)(\d)`)
	gluedBefore = regexp.MustCompile(`(\d)(flash|pro)`)

	// kimi matches `kimi 3.1` and `k2.6`, which are Kimi K3.1 and K2.6.
	kimiWithoutK = regexp.MustCompile(`^kimi (\d)`)
	kimiAlone    = regexp.MustCompile(`^k(\d)`)

	// deepSeek matches `v4.1 flash` and `ds-v4`.
	deepSeekAlone = regexp.MustCompile(`^v(\d)`)
	deepSeekShort = regexp.MustCompile(`^ds[ -]`)
)

// parse reads the name of a row, such as `6.1-sol ShortCo Cd Inp Std Gl 1M
// Tokens`. It refuses rows it doesn't understand completely.
func parse(product, name string) (meters.Meter, bool) {
	brand, isModel := brands[product]
	if !isModel {
		return meters.Meter{}, false
	}

	found := map[string]bool{}

	var model []string

	for word := range strings.FieldsSeq(strings.ToLower(name)) {
		meaning, isWord := words[word]
		if !isWord {
			// A word after the first abbreviation isn't part of the name.
			if len(found) > 0 {
				return meters.Meter{}, false
			}

			model = append(model, word)

			continue
		}

		if meaning != "" {
			found[meaning] = true
		}
	}

	kind, hasKind := kindOf(found)
	if found[wordSkip] || !hasKind || len(model) == 0 {
		return meters.Meter{}, false
	}

	meter := meters.Meter{Model: modelName(brand, strings.Join(model, " ")), Scope: meters.ScopeGlobal, Long: found[wordLong], Kind: kind}

	switch {
	case found[wordZone]:
		meter.Scope = meters.ScopeZone
	case found[wordRegion]:
		meter.Scope = meters.ScopeRegion
	}

	return meter, true
}

func kindOf(found map[string]bool) (meters.Kind, bool) {
	switch {
	case found[wordWrite]:
		return meters.KindCacheWrite, found[wordCached]
	case found[wordCached]:
		return meters.KindCacheRead, !found[wordOutput]
	case found[wordOutput]:
		return meters.KindOutput, !found[wordInput]
	default:
		return meters.KindInput, found[wordInput]
	}
}

func modelName(brand, name string) string {
	if brand == "gpt-" {
		if parts := gpt.FindStringSubmatch(name); parts != nil {
			version := parts[1]
			if parts[2] != "" {
				version += "." + parts[2]
			}

			return brand + version + "-" + parts[3]
		}

		return brand + name
	}

	name = gluedBefore.ReplaceAllString(gluedAfter.ReplaceAllString(name, "$1 $2"), "$1 $2")

	if brand != "" {
		return brand + name
	}

	name = kimiAlone.ReplaceAllString(kimiWithoutK.ReplaceAllString(name, "kimi k$1"), "kimi k$1")

	return deepSeekShort.ReplaceAllString(deepSeekAlone.ReplaceAllString(name, "deepseek v$1"), "deepseek ")
}
