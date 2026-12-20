package app

import (
	"context"
	"io"
	"net/http"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/config/lock"
	"github.com/spechtlabs/ai-gateway/pkg/guard/policy"
	"github.com/spechtlabs/ai-gateway/pkg/lifecycle"
	"github.com/spechtlabs/ai-gateway/pkg/metering/budget"
	"github.com/spechtlabs/ai-gateway/pkg/routing/route"
	"github.com/spechtlabs/ai-gateway/pkg/state"
	"github.com/spechtlabs/ai-gateway/pkg/worker"
)

// Worker runs the background jobs until ctx ends.
func (app *App) Worker(ctx context.Context, path string) humane.Error {
	settings, loadErr := app.LoadConfig(ctx, path)
	if loadErr != nil {
		return loadErr
	}

	signals, signalsErr := app.newSignals(ctx, "worker")
	if signalsErr != nil {
		return signalsErr
	}
	defer signals.close(ctx)

	connections := app.newConnections(settings)

	shared, sharedErr := connections.newRedis(settings.State.Redis)
	if sharedErr != nil {
		return sharedErr
	}
	defer func() { _ = shared.Close() }()

	provers, proversErr := connections.newProvers(settings)
	if proversErr != nil {
		return proversErr
	}

	options := []worker.Option{worker.WithProvers(provers), worker.WithDocuments(connections.documents(settings)...), worker.WithQuotas(shared, quotas(settings)...)}

	if settings.Store.Postgres.Address != "" {
		database, databaseErr := connections.newDatabase(ctx, settings)
		if databaseErr != nil {
			return databaseErr
		}
		defer database.Close()

		if readyErr := ready(ctx, settings, database); readyErr != nil {
			return readyErr
		}

		options = append(options, worker.WithDatabase(database))
	}

	if !settings.Development {
		options = append(options, worker.WithPrices(&prices{connections: connections, read: func(ctx context.Context) (*config.Config, *lock.File, humane.Error) {
			return app.ReadConfig(ctx, path)
		}}))
	}

	jobs := worker.New(processID(), shared, settings, signals.Logger, options...)
	if exportErr := jobs.Export(signals.meters); exportErr != nil {
		return exportErr
	}

	stopped := make(chan struct{})

	go func() {
		defer close(stopped)

		jobs.Run(ctx)
	}()

	mux := http.NewServeMux()
	// The worker has no address for people. Should a proxy ever send one of
	// theirs here, the metrics still don't answer on it.
	mux.Handle("GET /metrics", private(settings.Server.PublicURL, private(settings.DashboardURL(), signals.meters.Handler())))

	runErr := lifecycle.NewServer(settings.Worker.Listen, mux, signals.Logger, lifecycle.WithDrainTimeout(closeTimeout)).Run(ctx)

	<-stopped

	return runErr
}

// quotas are the models that have a quota at an upstream.
func quotas(settings *config.Config) []worker.Quota {
	var found []worker.Quota

	table := route.New(settings.Routes, settings.Upstreams)

	for name, upstream := range settings.Upstreams {
		for _, entry := range upstream.Models {
			if target, known := table.Get(name, entry.Model); known && target.Quota != nil {
				found = append(found, worker.Quota{Model: entry.Model, Candidate: candidateOf(target)})
			}
		}
	}

	return found
}

// candidateOf returns a model at an upstream as the shared state knows it.
func candidateOf(target route.Target) state.Candidate {
	candidate := state.Candidate{Upstream: target.Upstream, ModelID: target.ModelID}
	if target.Quota != nil {
		candidate.Pool = &state.Pool{
			Limit: target.Quota.TokensPerMinute, CountsCache: target.Quota.CountsCacheReads,
			NewUntil: target.Quota.NewUntil, RunningUntil: target.Quota.RunningUntil,
		}
	}

	return candidate
}

// documents are the files that replicas get from the workers.
func (connections *connections) documents(settings *config.Config) []worker.Document {
	var documents []worker.Document

	if settings.UserLimits != "" {
		documents = append(documents, worker.Document{
			Name: state.DocumentLimits,
			Read: func(ctx context.Context) ([]byte, humane.Error) {
				return connections.files.Read(ctx, settings.UserLimits)
			},
			Check: func(content []byte) humane.Error {
				_, parseErr := budget.ParseLimits(content, settings.Budgets)

				return parseErr
			},
		})
	}

	if settings.Policies != "" {
		documents = append(documents, worker.Document{
			Name: state.DocumentPolicies,
			Read: func(ctx context.Context) ([]byte, humane.Error) {
				if strings.HasSuffix(strings.SplitN(settings.Policies, "#", 2)[0], ".zip") {
					return connections.files.Read(ctx, settings.Policies)
				}

				return policy.Pack(settings.Policies)
			},
			Check: func(content []byte) humane.Error {
				_, unpackErr := policy.Unpack(content)

				return unpackErr
			},
		})
	}

	return documents
}

// ImportUsage charges the requests found in a log. See worker.Import.
func (app *App) ImportUsage(ctx context.Context, settings *config.Config, log io.Reader) (int, humane.Error) {
	shared, sharedErr := app.newConnections(settings).newRedis(settings.State.Redis)
	if sharedErr != nil {
		return 0, sharedErr
	}
	defer func() { _ = shared.Close() }()

	return worker.Import(ctx, shared, log)
}
