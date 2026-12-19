// Package aws reads what AWS says about models on Bedrock.
//
//	aws.go      the Source
//	prices.go   the public price list
//	account.go  inference profiles, retirement dates and quotas, with a login
package aws

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/credential"
	"github.com/spechtlabs/ai-gateway/pkg/credential/rest"
	"github.com/spechtlabs/ai-gateway/pkg/metering/catalog"
	"github.com/spechtlabs/ai-gateway/pkg/metering/catalog/known"
	"github.com/spechtlabs/ai-gateway/pkg/metering/catalog/meters"
)

const (
	// The origins of values that aren't from the price list.
	originCard     = "aws model card"
	originAccount  = "aws account"
	originQuotas   = "aws service quotas"
	originDefaults = "aws service quotas, default"

	// priceTimeout and priceLimit fit the price files, which have a few
	// megabytes.
	priceTimeout = 2 * time.Minute
	priceLimit   = 64 << 20
)

// Logins returns the login of an upstream by its configured name for a
// signing name, such as `bedrock`. Nil means that there is none.
type Logins func(upstream, service string) credential.Login

// Source reads each list once and keeps it.
type Source struct {
	logins     Logins
	priceURL   string
	controlURL string
	quotaURL   string
	rest       *rest.Client
	prices     *rest.Client

	mutex    sync.Mutex
	tables   map[string]*meters.Table
	accounts map[string]*account
}

var _ catalog.Source = (*Source)(nil)

// Option configures a Source.
type Option func(*Source)

// WithLogins adds what only the account knows: which profiles exist, where
// they run, when models end, and the quotas.
func WithLogins(logins Logins) Option {
	return func(source *Source) { source.logins = logins }
}

// WithPriceURL replaces the address of the public price list.
func WithPriceURL(address string) Option {
	return func(source *Source) { source.priceURL = strings.TrimSuffix(address, "/") }
}

// WithAccountURLs replaces the addresses of Bedrock's control plane and of
// Service Quotas. `%s` stands for the region.
func WithAccountURLs(control, quotas string) Option {
	return func(source *Source) { source.controlURL, source.quotaURL = control, quotas }
}

// New returns a source. Without logins it only uses public information.
func New(options ...Option) *Source {
	source := &Source{
		logins:   func(string, string) credential.Login { return nil },
		priceURL: priceURL, controlURL: controlURL, quotaURL: quotaURL,
		rest: rest.New(), prices: rest.New(rest.WithTimeout(priceTimeout), rest.WithLimit(priceLimit)),
		tables: map[string]*meters.Table{}, accounts: map[string]*account{},
	}
	for _, option := range options {
		option(source)
	}

	return source
}

// Name implements catalog.Source.
func (source *Source) Name() string { return "aws price list" }

// Role implements catalog.Source.
func (source *Source) Role(upstream config.Upstream) catalog.Role {
	if upstream.Type == config.UpstreamBedrock {
		return catalog.RoleOwn
	}

	return catalog.RoleNone
}

// Lookup implements catalog.Source.
func (source *Source) Lookup(ctx context.Context, question catalog.Question) (catalog.Facts, humane.Error) {
	facts := catalog.Facts{Origins: map[string]string{}}

	source.card(&facts, question)

	if accountErr := source.account(ctx, &facts, question); accountErr != nil {
		facts.Notes = append(facts.Notes, "The AWS account could not be read, so only public information is used: "+accountErr.Error())
	}

	table, priceErr := source.table(ctx, question.Upstream.Region)
	if priceErr != nil {
		facts.Notes = append(facts.Notes, priceErr.Error())

		return facts, nil
	}

	scope := meters.ScopeRegion
	if known.Scope(usedID(question, facts)) == catalog.RegionGlobal || slices.Contains(facts.Regions, catalog.RegionGlobal) {
		scope = meters.ScopeGlobal
	}

	price, notes := table.Price(question.Model, scope)
	facts.Price = price
	facts.Notes = append(facts.Notes, notes...)

	return facts, nil
}

// card adds what the model card says.
func (source *Source) card(facts *catalog.Facts, question catalog.Question) {
	card, exists := known.BedrockCard(question.Model)
	if !exists {
		return
	}

	facts.Quota.OutputWeight = card.OutputWeight
	facts.Retires = card.Retires
	facts.Limits = config.Limits{ContextWindow: card.ContextWindow, MaxOutput: card.MaxOutput}
	facts.ID = card.ID

	for _, field := range []string{
		catalog.FieldOutputWeight, catalog.FieldRetires, catalog.FieldContextWindow, catalog.FieldMaxOutput, catalog.FieldID, catalog.FieldRegions,
	} {
		facts.Origins[field] = originCard
	}

	if scope := question.Upstream.ProfileScope; scope != "" && !card.RegionOnly {
		facts.ID = scope + "." + card.ID
	}

	// A model ID without a profile stays in its region.
	if id := usedID(question, *facts); known.Scope(id) == "" && !strings.HasPrefix(id, "arn:") {
		facts.Regions = []string{question.Upstream.Region}
	}
}

// account adds what only the account knows.
func (source *Source) account(ctx context.Context, facts *catalog.Facts, question catalog.Question) humane.Error {
	if source.logins(question.Name, serviceBedrock) == nil {
		facts.Notes = append(facts.Notes, "There is no login for AWS, so the ID, its regions and the quota weren't checked in the account.")

		return nil
	}

	found, readErr := source.read(ctx, question)
	if readErr != nil {
		return readErr
	}

	if chooseErr := source.chooseID(ctx, facts, question, found); chooseErr != nil {
		return chooseErr
	}

	if date := found.retires[known.BareID(usedID(question, *facts))]; date != "" {
		facts.Retires = date
		facts.Origins[catalog.FieldRetires] = originAccount
	}

	if question.Upstream.Quota.Source == "" {
		return nil
	}

	return source.quota(ctx, facts, question, found)
}

// chooseID finds the profile of the scope the upstream wants, and reads where
// it really runs. AWS warns against trusting the prefix of the ID.
// https://docs.aws.amazon.com/bedrock/latest/userguide/inference-profiles-support.html
func (source *Source) chooseID(ctx context.Context, facts *catalog.Facts, question catalog.Question, found *account) humane.Error {
	id := usedID(question, *facts)
	if id == "" {
		id = found.find(question.Model, question.Upstream.ProfileScope)
	}

	if id == "" {
		facts.Notes = append(facts.Notes, "AWS doesn't list this model in the region. Set its `id`.")

		return nil
	}

	chosen, exists := found.profiles[id]

	switch {
	case exists:
	case strings.HasPrefix(id, "arn:"):
		read, readErr := source.profile(ctx, question, id)
		if readErr != nil {
			return readErr
		}

		chosen = read
	case id == known.BareID(id):
		facts.ID, facts.Origins[catalog.FieldID] = id, originAccount

		return nil
	case question.ID != "":
		facts.Regions = nil
		facts.Notes = append(facts.Notes, fmt.Sprintf("The account has no inference profile %q.", id))

		return nil
	default:
		facts.ID, facts.Regions = known.BareID(id), []string{question.Upstream.Region}
		facts.Notes = append(facts.Notes, fmt.Sprintf("The account has no inference profile %q, so the model ID of the region is used.", id))

		return nil
	}

	facts.ID, facts.Regions = id, chosen.regions
	facts.Origins[catalog.FieldID], facts.Origins[catalog.FieldRegions] = originAccount, originAccount

	return nil
}

// usedID is the string requests carry.
func usedID(question catalog.Question, facts catalog.Facts) string {
	return cmp.Or(question.ID, facts.ID)
}
