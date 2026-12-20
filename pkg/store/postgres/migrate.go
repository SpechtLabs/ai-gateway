package postgres

import (
	"context"
	"embed"
	"fmt"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/store/postgres/schema"
)

// The migrations. How to write one is in migrations/README.md.
//
//go:embed migrations/*.sql
var migrationFiles embed.FS

// The advisory locks. Postgres shares them between all connections to the
// same database. The migrations have 715_001, see the package schema.
const (
	lockPartition = 715_003
	lockOwner     = 715_004
)

// Migrations returns the migrations this binary contains, in order.
func Migrations() ([]schema.Migration, humane.Error) {
	return schema.Load(migrationFiles, "migrations")
}

func (database *Database) runner() (*schema.Runner, humane.Error) {
	migrations, loadErr := Migrations()
	if loadErr != nil {
		return nil, loadErr
	}

	return schema.New(migrations, schema.WithBinary(database.binary), schema.WithProgress(database.progress)), nil
}

// Migrate implements store.Schema. It returns when the tables are up to date
// and every index is built, which can take long on a large database.
func (database *Database) Migrate(ctx context.Context) humane.Error {
	runner, runnerErr := database.runner()
	if runnerErr != nil {
		return runnerErr
	}

	if ownerErr := database.prepareOwner(ctx); ownerErr != nil {
		return ownerErr
	}

	// The lock belongs to one connection, which the migration keeps.
	connection, acquireErr := database.pool.Acquire(ctx)
	if acquireErr != nil {
		return humane.Wrap(acquireErr, "Postgres can't be reached.", advice)
	}
	defer connection.Release()

	if _, upErr := runner.Up(ctx, connection.Conn()); upErr != nil {
		return humane.Wrap(upErr, "The tables could not be brought up to date.", "Check that the login owns the tables.", "Run `aigw migrate status` to see how far it got.")
	}

	return nil
}

// SchemaStatus says which migrations ran, which are missing, and which
// indexes are still being built.
func (database *Database) SchemaStatus(ctx context.Context) (schema.Status, humane.Error) {
	runner, runnerErr := database.runner()
	if runnerErr != nil {
		return schema.Status{}, runnerErr
	}

	return runner.Status(ctx, database.pool)
}

// Current implements store.Schema. Newer tables are fine, because this
// binary may be the old one of a rollout.
func (database *Database) Current(ctx context.Context) humane.Error {
	status, statusErr := database.SchemaStatus(ctx)
	if statusErr != nil {
		return statusErr
	}

	if len(status.Pending) > 0 {
		return humane.New(fmt.Sprintf("The tables have version %d, and this binary needs version %d.", status.Version, status.Needed),
			"Run `aigw migrate` before this version starts, or set `store.postgres.migrate: auto`.")
	}

	return nil
}
