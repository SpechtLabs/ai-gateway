package app

import (
	"context"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/config/lock"
	"github.com/spechtlabs/ai-gateway/pkg/credential"
	"github.com/spechtlabs/ai-gateway/pkg/metering/catalog"
	"github.com/spechtlabs/ai-gateway/pkg/metering/catalog/source/anthropic"
	"github.com/spechtlabs/ai-gateway/pkg/metering/catalog/source/aws"
	"github.com/spechtlabs/ai-gateway/pkg/metering/catalog/source/azure"
	"github.com/spechtlabs/ai-gateway/pkg/metering/catalog/source/vercel"
	"github.com/spechtlabs/ai-gateway/pkg/store"
)

// ResolveCatalog asks the providers about every configured model. Offline
// uses public price lists only.
func (app *App) ResolveCatalog(ctx context.Context, settings *config.Config, offline bool) ([]catalog.Entry, []catalog.Warning, humane.Error) {
	return catalog.Resolve(ctx, settings, app.newConnections(settings).sources(settings, offline)...)
}

// sources are the providers' lists. Each one is read once, so every refresh
// needs new ones.
func (connections *connections) sources(settings *config.Config, offline bool) []catalog.Source {
	if offline {
		return []catalog.Source{aws.New(), azure.New(), vercel.New()}
	}

	return []catalog.Source{
		aws.New(aws.WithLogins(func(name, service string) credential.Login {
			upstream := settings.Upstreams[name]

			return connections.connector.AWS(service, upstream.Region, upstream.Role)
		})),
		azure.New(azure.WithLogins(func(name string) credential.Login {
			upstream := settings.Upstreams[name]
			if upstream.Subscription == "" {
				return nil
			}

			return connections.connector.Azure(upstream)
		})),
		anthropic.New(func(name string) credential.Login {
			login, loginErr := connections.connector.Anthropic(settings.Upstreams[name])
			if loginErr != nil {
				return nil
			}

			return login
		}),
		vercel.New(),
	}
}

// NewLock returns the lock file for what the providers said.
func NewLock(entries []catalog.Entry) *lock.File {
	file := &lock.File{Upstreams: map[string][]lock.Model{}}

	for _, entry := range entries {
		file.Upstreams[entry.Upstream] = append(file.Upstreams[entry.Upstream], lock.Model{
			Model: entry.Model, ID: entry.ID, Endpoint: entry.Endpoint, Formats: entry.Formats, Price: entry.Public, Limits: entry.Limits,
			Capabilities: entry.Capabilities, Quota: entry.Quota, Retires: entry.Retires, Sources: entry.Origins,
		})
	}

	return file
}

// prices looks up the public prices again and applies the configuration to
// them, as the lock file does at the start.
type prices struct {
	connections *connections
	read        func(ctx context.Context) (*config.Config, *lock.File, humane.Error)
}

// Current implements worker.Prices. A model whose price can't be found keeps
// the one from the lock file.
func (prices *prices) Current(ctx context.Context) ([]store.Price, humane.Error) {
	// Completing a configuration changes it, so this needs its own copy.
	settings, locked, readErr := prices.read(ctx)
	if readErr != nil {
		return nil, readErr
	}

	locked.Identify(settings)

	entries, _, resolveErr := catalog.Resolve(ctx, settings, prices.connections.sources(settings, true)...)
	if resolveErr != nil {
		return nil, resolveErr
	}

	for _, entry := range entries {
		if entry.Public.Input == nil || entry.Public.Output == nil {
			continue
		}

		locked.SetPrice(entry.Upstream, entry.Model, entry.Public)
	}

	locked.Apply(settings)

	var found []store.Price

	for name, upstream := range settings.Upstreams {
		for _, entry := range upstream.Models {
			if entry.Price.Free || (entry.Price.Input != nil && entry.Price.Output != nil) {
				found = append(found, store.Price{Upstream: name, Model: entry.Model, Price: entry.Price})
			}
		}
	}

	return found, nil
}
