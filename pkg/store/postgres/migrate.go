package postgres

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	humane "github.com/sierrasoftworks/humane-errors-go"
)

// The migrations only go forward. During a rollout the previous release runs
// on the new tables, so a migration may add things, and only removes what
// the previous release doesn't use anymore. Never edit one that was released.
//
//go:embed migrations/*.sql
var migrationFiles embed.FS

// The advisory locks. Postgres shares them between all connections to the
// same database.
const (
	lockMigrate   = 715_001
	lockNumber    = 715_002
	lockPartition = 715_003
)

// undefinedTable is the code Postgres returns for a missing table.
const undefinedTable = "42P01"

type migration struct {
	version int
	name    string
	script  string
}

// migrations returns the embedded files in order. fs.ReadDir sorts them.
func migrations() ([]migration, humane.Error) {
	entries, listErr := fs.ReadDir(migrationFiles, "migrations")
	if listErr != nil {
		return nil, humane.Wrap(listErr, "The migrations are missing from the binary.", "Build it again.")
	}

	found := make([]migration, 0, len(entries))

	for _, entry := range entries {
		script, readErr := fs.ReadFile(migrationFiles, "migrations/"+entry.Name())
		number, _, _ := strings.Cut(entry.Name(), "_")
		version, parseErr := strconv.Atoi(number)

		if fileErr := errors.Join(readErr, parseErr); fileErr != nil {
			return nil, humane.Wrap(fileErr, fmt.Sprintf("The migration %q can't be read.", entry.Name()), "Name it such as `0002_add_something.sql`.")
		}

		found = append(found, migration{version: version, name: entry.Name(), script: string(script)})
	}

	return found, nil
}

// Migrate implements store.Schema.
func (database *Database) Migrate(ctx context.Context) humane.Error {
	all, listErr := migrations()
	if listErr != nil {
		return listErr
	}

	if ownerErr := database.prepareOwner(ctx); ownerErr != nil {
		return ownerErr
	}

	// One transaction holds the lock and all changes, so a failure leaves
	// the old tables as they were.
	migrateErr := database.transact(ctx, func(transaction pgx.Tx) error {
		_, prepareErr := transaction.Exec(ctx, fmt.Sprintf(`
			SET LOCAL statement_timeout = 0;
			SELECT pg_advisory_xact_lock(%d);
			CREATE TABLE IF NOT EXISTS schema_migrations (
				version    integer PRIMARY KEY,
				name       text NOT NULL,
				applied_at timestamptz NOT NULL DEFAULT now()
			)`, lockMigrate))
		if prepareErr != nil {
			return prepareErr
		}

		applied, versionErr := schemaVersion(ctx, transaction)
		if versionErr != nil {
			return versionErr
		}

		for _, next := range all {
			if next.version <= applied {
				continue
			}

			if applyErr := apply(ctx, transaction, next); applyErr != nil {
				return applyErr
			}
		}

		return nil
	})
	if migrateErr != nil {
		return humane.Wrap(migrateErr, "The tables could not be brought up to date.", "Check that the login owns the tables.", advice)
	}

	return nil
}

func apply(ctx context.Context, transaction pgx.Tx, next migration) humane.Error {
	if _, applyErr := transaction.Exec(ctx, next.script); applyErr != nil {
		return humane.Wrap(applyErr, fmt.Sprintf("The migration %q failed.", next.name), "Nothing was changed. Correct the cause and run it again.")
	}

	if _, recordErr := transaction.Exec(ctx, `INSERT INTO schema_migrations (version, name) VALUES ($1, $2)`, next.version, next.name); recordErr != nil {
		return humane.Wrap(recordErr, fmt.Sprintf("The migration %q could not be recorded.", next.name), advice)
	}

	return nil
}

// Current implements store.Schema. Newer tables are fine, because this
// binary may be the old one of a rollout.
func (database *Database) Current(ctx context.Context) humane.Error {
	all, listErr := migrations()
	if listErr != nil {
		return listErr
	}

	applied, versionErr := schemaVersion(ctx, database.pool)
	if failure, isPostgres := errors.AsType[*pgconn.PgError](versionErr); isPostgres && failure.Code == undefinedTable {
		applied, versionErr = 0, nil
	}

	if versionErr != nil {
		return humane.Wrap(versionErr, "The version of the tables could not be read.", advice)
	}

	if needed := all[len(all)-1].version; applied < needed {
		return humane.New(fmt.Sprintf("The tables have version %d, and this binary needs version %d.", applied, needed),
			"Run the migrations before this version starts.")
	}

	return nil
}

// querier is a connection or a transaction.
type querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func schemaVersion(ctx context.Context, connection querier) (int, error) {
	var version int

	scanErr := connection.QueryRow(ctx, `SELECT coalesce(max(version), 0) FROM schema_migrations`).Scan(&version)

	return version, scanErr
}
