// Package catalog finds out what each model is called at each upstream, what
// it costs and what it can do.
//
//	catalog.go  entries, warnings and the Source interface
//	resolve.go  asks the sources and merges their answers
//	check.go    what a person should look at
//	price.go    reads amounts of money
//	known/      facts that providers only write down for people
//	meters/     collects price lists that have one row per kind of token
//	source/     the providers' own lists
//
// `aigw config resolve` writes the result into the lock file. The running
// gateway never asks.
//
// For every value, the configuration wins over the upstream's own list, and
// that wins over Vercel's public price list. Each value remembers where it
// came from. A price nobody lists stays missing, because a guess of 0 would
// bypass every budget.
package catalog

import (
	"context"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/config"
)

// The names of values in Entry.Origins.
const (
	FieldID            = "id"
	FieldEndpoint      = "endpoint"
	FieldFormats       = "formats"
	FieldInput         = "price.input"
	FieldOutput        = "price.output"
	FieldCacheRead     = "price.cacheRead"
	FieldCacheWrite    = "price.cacheWrite"
	FieldCacheWrite1h  = "price.cacheWrite1h"
	FieldTiers         = "price.tiers"
	FieldContextWindow = "limits.contextWindow"
	FieldMaxOutput     = "limits.maxOutput"
	FieldWebSearch     = "capabilities.webSearch"
	FieldVision        = "capabilities.vision"
	FieldPDF           = "capabilities.pdf"
	FieldTools         = "capabilities.tools"
	FieldReasoning     = "capabilities.reasoning"
	FieldTokens        = "quota.tokensPerMinute"
	FieldOutputWeight  = "quota.outputWeight"
	FieldRetires       = "retires"
	FieldRegions       = "regions"
)

// OriginConfig is the origin of values from the configuration.
const OriginConfig = "config"

// Entry is a model at an upstream with every value merged.
type Entry struct {
	// Upstream is the configured name.
	Upstream string

	// Model is the name clients use.
	Model string

	// ID is the string the provider receives.
	ID string

	// Endpoint is `runtime` or `mantle` on Bedrock.
	Endpoint string

	// Formats are the API formats, the native one first.
	Formats []string

	// Price is what applies: the configured rates, completed with the
	// provider's. Discounts are not applied.
	Price config.Price

	// Public holds the provider's rates without the configured ones.
	Public config.Price

	// Limits are the sizes the model can handle.
	Limits config.Limits

	// Capabilities are features the model has here.
	Capabilities config.Capabilities

	// Quota is the size of the pool and the weight of output.
	Quota config.ModelQuota

	// Retires is the date the provider announced, such as `2027-06-30`.
	Retires string

	// Regions are where the provider may process requests, as far as it
	// says. `global` means anywhere.
	Regions []string

	// Origins says where each value came from, by the Field names.
	Origins map[string]string
}

// Warning is something a person should look at.
type Warning struct {
	// Upstream is the configured name.
	Upstream string

	// Model is the name clients use. Empty means the whole upstream.
	Model string

	// Message says what is wrong and what to do.
	Message string

	// Blocking is set when the gateway must not run with this entry.
	Blocking bool
}

// Role says what a source is to an upstream.
type Role int

// The roles.
const (
	// RoleNone means that the source knows nothing about the upstream.
	RoleNone Role = iota

	// RoleOwn means that the source is the upstream's own list.
	RoleOwn

	// RoleReference means that the source knows the same models at another
	// provider. It fills what is still missing.
	RoleReference
)

// Question asks about one model at one upstream.
type Question struct {
	// Name is the configured name of the upstream.
	Name string

	// Upstream is its configuration.
	Upstream config.Upstream

	// Model is the name clients use.
	Model string

	// ID is the string the provider receives. Empty asks the source for it.
	ID string
}

// Facts are what a source knows. Everything it doesn't know stays empty.
type Facts struct {
	// ID is the string the provider receives.
	ID string

	// Endpoint is `runtime` or `mantle` on Bedrock.
	Endpoint string

	// Price holds the rates in US dollars per million tokens.
	Price config.Price

	// Limits are the sizes the model can handle.
	Limits config.Limits

	// Capabilities are features the model has here.
	Capabilities config.Capabilities

	// Quota is the size of the pool and the weight of output.
	Quota config.ModelQuota

	// Retires is the announced date.
	Retires string

	// Regions are where requests may be processed.
	Regions []string

	// Origins names a more exact origin than the source for some values.
	Origins map[string]string

	// Notes are warnings about this model.
	Notes []string
}

// Source is one provider's list.
type Source interface {
	// Name appears as the origin of the values.
	Name() string

	// Role says what the source is to an upstream.
	Role(upstream config.Upstream) Role

	// Lookup returns what the source knows. A model it doesn't know is not
	// an error.
	Lookup(ctx context.Context, question Question) (Facts, humane.Error)
}
