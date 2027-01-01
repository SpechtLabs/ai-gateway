package app

import (
	"context"
	"io"
	"net/http"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"go.uber.org/zap"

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

	jobs, openErr := app.openWorker(ctx, settings, path, app.newConnections(settings))
	if openErr != nil {
		return openErr
	}
	defer jobs.close(ctx)

	// Published before the worker reports ready, and then every minute. A
	// worker decides no request, so files it can't use don't stop it: it
	// says so, keeps the last valid version published, and still stores
	// what requests cost.
	if prepareErr := jobs.prepare(ctx); prepareErr != nil {
		return prepareErr
	}

	stopped := make(chan struct{})

	go func() {
		defer close(stopped)

		jobs.work(ctx)
	}()

	mux := http.NewServeMux()
	// The worker has no address for people. Should a proxy ever send one of
	// theirs here, the metrics still don't answer on it.
	mux.Handle("GET /metrics", private(settings.Server.PublicURL, private(settings.DashboardURL(), jobs.signals.meters.Handler())))

	runErr := lifecycle.NewServer(settings.Worker.Listen, mux, jobs.signals.Logger, lifecycle.WithDrainTimeout(closeTimeout)).Run(ctx)

	<-stopped

	return runErr
}

// openWorker builds the background jobs. path is the configuration file,
// which the prices are read from again and again.
func (app *App) openWorker(ctx context.Context, settings *config.Config, path string, connections *connections) (*role, humane.Error) {
	background, roleErr := app.newRole(ctx, "worker")
	if roleErr != nil {
		return nil, roleErr
	}

	signals := background.signals

	shared, release, sharedErr := connections.openRedis(settings.State.Redis)
	if sharedErr != nil {
		return background.failed(ctx, sharedErr)
	}

	background.later(release)

	provers, proversErr := connections.newProvers(settings)
	if proversErr != nil {
		return background.failed(ctx, proversErr)
	}

	options := []worker.Option{worker.WithProvers(provers), worker.WithDocuments(connections.documents(settings)...), worker.WithQuotas(shared, quotas(settings)...)}
	stored := settings.Store.Postgres.Address != ""

	if stored {
		database, giveBack, databaseErr := connections.openDatabase(ctx, settings)
		if databaseErr != nil {
			return background.failed(ctx, databaseErr)
		}

		background.later(giveBack)

		// Content is taken from Redis also while `store.content` is off,
		// so that what a replica with older settings hands over is thrown
		// away instead of waiting there.
		options = append(options, worker.WithDatabase(database), worker.WithContents(shared), worker.WithDenials(shared), worker.WithCalls(shared), worker.WithVault(shared))

		documents := connections.documents(settings)
		if settings.SCIM.Enabled() {
			documents = append(documents, directoryDocument(settings, database))
		}

		if pinned := pinnedServers(settings); len(pinned) > 0 {
			documents = append(documents, toolsDocument(database, pinned))
		}

		if len(settings.MCP.Servers) > 0 {
			documents = append(documents, stopsDocument(database, time.Now))
		}

		options = append(options, worker.WithDocuments(documents...))
	}

	if !settings.Development {
		options = append(options, worker.WithPrices(&prices{connections: connections, read: func(ctx context.Context) (*config.Config, *lock.File, humane.Error) {
			return app.ReadConfig(ctx, path)
		}}))
	}

	jobs := worker.New(processID(), shared, settings, signals.Logger, options...)
	if exportErr := jobs.Export(signals.meters); exportErr != nil {
		return background.failed(ctx, exportErr)
	}

	background.work = jobs.Run
	background.prepare = jobs.PublishDocuments

	if stored {
		background.flush = func(ctx context.Context) { storeLast(ctx, shared, signals) }
	}

	return background, nil
}

// lastCheck is the pause between two looks at the events that wait.
const lastCheck = 50 * time.Millisecond

// storeLast waits until the jobs, which still run, have stored the usage
// events that wait in Redis. A worker of its own leaves them to the next
// worker. Where the worker stops together with the replica that wrote them,
// there may be no next one for a while.
//
// Stopping the jobs first and storing the rest afterwards would not do: an
// event a job was holding when it stopped comes again only minutes later.
func storeLast(ctx context.Context, events state.Jobs, signals *signals) {
	lastCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), closeTimeout)
	defer cancel()

	for {
		waiting, _, countErr := events.Backlog(lastCtx)
		if countErr == nil && waiting == 0 {
			return
		}

		select {
		case <-lastCtx.Done():
			signals.Logger.Ctx(lastCtx).Warn("the last usage events are not stored yet, they wait in Redis", zap.Int64("events", waiting), zap.Error(countErr))

			return
		case <-time.After(lastCheck): //nolint:golint-sl,nolintlint // A pause between two looks. Nothing depends on when it ends.
		}
	}
}

// quotas are the models that have a quota at an upstream.
func quotas(settings *config.Config) []worker.Quota {
	var found []worker.Quota

	table := route.New(settings.Upstreams)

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
				if _, parseErr := budget.ParseLimits(content, settings.Budgets); parseErr != nil {
					return parseErr
				}

				connections.own.note(state.DocumentLimits, content)

				return nil
			},
		})
	}

	if settings.Policies != "" {
		documents = append(documents, worker.Document{
			Name: state.DocumentPolicies,
			Read: func(ctx context.Context) ([]byte, humane.Error) {
				if packed(settings.Policies) {
					return connections.files.Read(ctx, settings.Policies)
				}

				return policy.Pack(settings.Policies)
			},
			// A tree of which any kind doesn't compile is not shared:
			// every replica keeps the last version that compiled in full.
			Check: func(content []byte) humane.Error {
				if _, unusable := policy.Unpack(content); unusable != nil {
					return unusable
				}

				connections.own.note(state.DocumentPolicies, content)

				return nil
			},
		})
	}

	return documents
}

// ImportUsage charges the requests found in a log. See worker.Import.
func (app *App) ImportUsage(ctx context.Context, settings *config.Config, log io.Reader) (worker.Imported, humane.Error) {
	shared, sharedErr := app.newConnections(settings).newRedis(settings.State.Redis)
	if sharedErr != nil {
		return worker.Imported{}, sharedErr
	}
	defer func() { _ = shared.Close() }()

	return worker.Import(ctx, shared, log, time.Now)
}
