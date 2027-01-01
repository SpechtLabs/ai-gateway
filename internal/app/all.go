package app

import (
	"context"
	"net/http"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"go.uber.org/zap"

	"github.com/spechtlabs/ai-gateway/pkg/adminapi"
	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/identity/scim"
	"github.com/spechtlabs/ai-gateway/pkg/lifecycle"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/connect"
	"github.com/spechtlabs/ai-gateway/pkg/store/postgres"
	"github.com/spechtlabs/ai-gateway/pkg/telemetry/metric"
)

// adminPaths are what the web UI, its API and the sign-in answer when one
// address serves everything. A load balancer in front of three services
// splits the same way, and the inference API has the rest.
func adminPaths() []string {
	return []string{"/ui", adminapi.UIPath, "/api/", "/auth/", "GET /{$}", scim.Path, "GET " + connect.DocumentPath}
}

// All runs the inference API, the web UI with its API, and the background
// jobs in one process, behind `server.listen`. It is for a trial or a small
// team: the three stop, start and scale together.
//
// With migrate it brings the database up to date first, under the lock of
// `aigw migrate`, so that two processes that start together don't both do it.
func (app *App) All(ctx context.Context, path string, migrate bool) humane.Error {
	settings, loadErr := app.LoadConfig(ctx, path)
	if loadErr != nil {
		return loadErr
	}

	if settings.Store.Postgres.Address == "" {
		return humane.New("One process for everything needs a database.", "Set `store.postgres.address`.", "Or run `aigw serve` alone, which needs none.")
	}

	if migrate {
		settings.Store.Postgres.Migrate = config.MigrateAuto
	}

	connections := app.newConnections(settings)

	store, storeErr := connections.newRedis(settings.State.Redis)
	if storeErr != nil {
		return storeErr
	}
	// The stores close last, after every role gave them back.
	defer func() { _ = store.Close() }()

	connections.pooled.redis = store

	// Before any role looks at what an earlier deployment published.
	if readErr := connections.readOwn(ctx, settings); readErr != nil {
		return readErr
	}

	inference, inferenceErr := app.openServe(ctx, settings, connections)
	if inferenceErr != nil {
		return inferenceErr
	}
	defer inference.close(ctx)

	logger := inference.signals.Logger

	database, databaseErr := connections.openStore(ctx, settings, func(message string) {
		logger.Ctx(ctx).Info("migrating the database", zap.String("step", message))
	})
	if databaseErr != nil {
		return databaseErr
	}
	defer database.Close()

	jobs, jobsErr := app.openWorker(ctx, settings, path, connections)
	if jobsErr != nil {
		return jobsErr
	}
	defer jobs.close(ctx)

	people, peopleErr := app.openAdmin(ctx, settings, path, connections)
	if peopleErr != nil {
		return peopleErr
	}
	defer people.close(ctx)

	// The jobs go on while the last requests finish, and stop after them.
	stopWork, workErr := jobs.begin(ctx)
	if workErr != nil {
		return workErr
	}
	defer stopWork()

	server := lifecycle.NewServer(settings.Server.Listen, together(settings, inference, jobs, people), logger,
		serveOptions(settings, func() bool { return inference.ready() && people.ready() }, inference.drain)...)

	// Stop taking requests and let open streams finish.
	runErr := server.Run(ctx)

	// Settle what they cost, let the jobs store it, and stop them.
	inference.flush(ctx)
	jobs.flush(ctx)
	stopWork()

	return runErr
}

// openStore connects to the database, brings its tables up to date where
// the settings say so, and shares it with the roles of the process.
func (connections *connections) openStore(ctx context.Context, settings *config.Config, progress func(message string)) (*postgres.Database, humane.Error) {
	database, databaseErr := connections.newDatabase(ctx, settings, postgres.WithProgress(progress))
	if databaseErr != nil {
		return nil, databaseErr
	}

	if readyErr := ready(ctx, settings, database); readyErr != nil {
		database.Close()

		return nil, readyErr
	}

	connections.pooled.database = database

	return database, nil
}

// together answers on one address what three services answer on theirs.
func together(settings *config.Config, inference, jobs, people *role) *http.ServeMux {
	gateway, dashboard := http.NewServeMux(), http.NewServeMux()
	inference.register(gateway)
	people.register(dashboard)

	mux := http.NewServeMux()
	mux.Handle("/", gateway)

	for _, pattern := range adminPaths() {
		mux.Handle(pattern, dashboard)
	}

	// As in every role, the metrics don't answer on an address for people.
	mux.Handle("GET /metrics", private(settings.Server.PublicURL, private(settings.DashboardURL(),
		metric.Together(inference.signals.meters, jobs.signals.meters, people.signals.meters))))

	return mux
}
