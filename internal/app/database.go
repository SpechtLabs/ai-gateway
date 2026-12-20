package app

import (
	"context"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/credential/roots"
	"github.com/spechtlabs/ai-gateway/pkg/store/postgres"
	"github.com/spechtlabs/ai-gateway/pkg/store/postgres/schema"
)

// Migrate brings the tables of the database up to date and finishes every
// index. Run it before a new version of the other roles starts. Progress
// takes a line for each step.
func (app *App) Migrate(ctx context.Context, settings *config.Config, progress func(message string)) humane.Error {
	database, databaseErr := app.schemaDatabase(ctx, settings, progress)
	if databaseErr != nil {
		return databaseErr
	}
	defer database.Close()

	return database.Migrate(ctx)
}

// SchemaStatus says which migrations ran, which this binary would run, and
// which indexes are still being built. It changes nothing.
func (app *App) SchemaStatus(ctx context.Context, settings *config.Config) (schema.Status, humane.Error) {
	database, databaseErr := app.schemaDatabase(ctx, settings, nil)
	if databaseErr != nil {
		return schema.Status{}, databaseErr
	}
	defer database.Close()

	return database.SchemaStatus(ctx)
}

func (app *App) schemaDatabase(ctx context.Context, settings *config.Config, progress func(message string)) (*postgres.Database, humane.Error) {
	if settings.Store.Postgres.Address == "" {
		return nil, humane.New("No database is configured.", "Set `store.postgres.address`.")
	}

	var options []postgres.Option
	if progress != nil {
		options = append(options, postgres.WithProgress(progress))
	}

	return app.newConnections(settings).newDatabase(ctx, settings, options...)
}

// ready checks that the tables are what this binary needs, and brings them
// up to date first if the config says so.
func ready(ctx context.Context, settings *config.Config, database *postgres.Database) humane.Error {
	if settings.Store.Postgres.Migrate == config.MigrateAuto {
		if migrateErr := database.Migrate(ctx); migrateErr != nil {
			return migrateErr
		}
	}

	return database.Current(ctx)
}

func (connections *connections) newDatabase(ctx context.Context, settings *config.Config, extra ...postgres.Option) (*postgres.Database, humane.Error) {
	configured := settings.Store.Postgres

	password, passwordErr := connections.password(configured.Password, "store.postgres.password")
	if passwordErr != nil {
		return nil, passwordErr
	}

	var sessions []string

	for _, budget := range settings.Budgets {
		if budget.Window.Type == config.WindowSession {
			sessions = append(sessions, budget.Name)
		}
	}

	options := append([]postgres.Option{postgres.WithSessionBudgets(sessions), postgres.WithBinary(connections.version)}, extra...)
	if password != nil {
		options = append(options, postgres.WithPassword(password))
	}

	authorities, authoritiesErr := connections.password(configured.CA, "store.postgres.ca")
	if authoritiesErr != nil {
		return nil, authoritiesErr
	}

	if authorities != nil {
		options = append(options, postgres.WithAuthorities(roots.New("store.postgres.ca", authorities)))
	}

	return postgres.Open(ctx, postgres.Settings{
		Address: configured.Address, Database: configured.Database, Username: configured.Username, TLS: configured.TLS, ServerName: configured.ServerName,
		Owner: configured.Owner, Members: configured.Members,
	}, options...)
}
