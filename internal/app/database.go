package app

import (
	"context"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/store/postgres"
)

// Migrate brings the tables of the database up to date. Run it before a new
// version of the other roles starts.
func (app *App) Migrate(ctx context.Context, settings *config.Config) humane.Error {
	if settings.Store.Postgres.Address == "" {
		return humane.New("No database is configured.", "Set `store.postgres.address`.")
	}

	database, databaseErr := app.newConnections(settings).newDatabase(ctx, settings)
	if databaseErr != nil {
		return databaseErr
	}
	defer database.Close()

	return database.Migrate(ctx)
}

func (connections *connections) newDatabase(ctx context.Context, settings *config.Config) (*postgres.Database, humane.Error) {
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

	options := []postgres.Option{postgres.WithSessionBudgets(sessions)}
	if password != nil {
		options = append(options, postgres.WithPassword(password))
	}

	return postgres.Open(ctx, postgres.Settings{
		Address: configured.Address, Database: configured.Database, Username: configured.Username, TLS: configured.TLS,
		Owner: configured.Owner, Members: configured.Members,
	}, options...)
}
