// Package azure reads Azure's public price list, and the deployments of a
// Foundry resource with a login.
//
//	azure.go        the Source
//	prices.go       the public price list
//	names.go        reads the abbreviated names of its rows
//	deployments.go  which deployments a resource has
package azure

import (
	"cmp"
	"context"
	"strings"
	"sync"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/credential"
	"github.com/spechtlabs/ai-gateway/pkg/credential/rest"
	"github.com/spechtlabs/ai-gateway/pkg/metering/catalog"
	"github.com/spechtlabs/ai-gateway/pkg/metering/catalog/known"
	"github.com/spechtlabs/ai-gateway/pkg/metering/catalog/meters"
)

const (
	originDeployment = "azure deployment"

	// defaultRegion is used while the resource's region is unknown. Global
	// prices are the same in the regions that were compared, eastus2 and
	// swedencentral, but not every region lists every model.
	defaultRegion = "eastus2"
)

// Logins returns the login of an upstream by its configured name for Azure's
// management API, or nil if there is none.
type Logins func(upstream string) credential.Login

// Source reads each list once and keeps it.
type Source struct {
	logins        Logins
	pricesURL     string
	managementURL string
	rest          *rest.Client

	mutex     sync.Mutex
	tables    map[string]*meters.Table
	resources map[string]*resource
}

var _ catalog.Source = (*Source)(nil)

// Option configures a Source.
type Option func(*Source)

// WithLogins adds what only the account knows: the deployments, where they
// run and their quotas.
func WithLogins(logins Logins) Option {
	return func(source *Source) { source.logins = logins }
}

// WithPricesURL replaces the address of the public price list.
func WithPricesURL(address string) Option {
	return func(source *Source) { source.pricesURL = strings.TrimSuffix(address, "/") }
}

// WithManagementURL replaces the address of Azure's management API.
func WithManagementURL(address string) Option {
	return func(source *Source) { source.managementURL = strings.TrimSuffix(address, "/") }
}

// New returns a source. Without logins it only uses public information.
func New(options ...Option) *Source {
	source := &Source{
		logins:    func(string) credential.Login { return nil },
		pricesURL: pricesURL, managementURL: managementURL, rest: rest.New(),
		tables: map[string]*meters.Table{}, resources: map[string]*resource{},
	}
	for _, option := range options {
		option(source)
	}

	return source
}

// Name implements catalog.Source.
func (source *Source) Name() string { return "azure price list" }

// Role implements catalog.Source.
func (source *Source) Role(upstream config.Upstream) catalog.Role {
	if upstream.Type == config.UpstreamFoundry {
		return catalog.RoleOwn
	}

	return catalog.RoleNone
}

// Lookup implements catalog.Source.
func (source *Source) Lookup(ctx context.Context, question catalog.Question) (catalog.Facts, humane.Error) {
	facts := catalog.Facts{Origins: map[string]string{}}
	region, scope := cmp.Or(question.Upstream.Region, defaultRegion), meters.ScopeGlobal

	found, chosen := source.deployment(ctx, &facts, question)
	if found != nil {
		region = cmp.Or(found.location, region)
	}

	if chosen != nil {
		scope = chosen.describe(&facts, region)
	}

	if known.IsClaude(question.Model) {
		// Azure's list has no prices for Claude.
		if scope == meters.ScopeZone {
			facts.Notes = append(facts.Notes, "Claude costs 1.1 times the global price in a data zone, and the price here is the global one. Set the price in the configuration.")
		}

		return facts, nil
	}

	table, priceErr := source.table(ctx, region)
	if priceErr != nil {
		facts.Notes = append(facts.Notes, priceErr.Error())

		return facts, nil
	}

	price, notes := table.Price(question.Model, scope)
	facts.Price = price
	facts.Notes = append(facts.Notes, notes...)

	return facts, nil
}
