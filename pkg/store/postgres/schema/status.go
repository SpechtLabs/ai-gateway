package schema

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	humane "github.com/sierrasoftworks/humane-errors-go"
)

// createRecord creates the table that remembers the migrations.
const createRecord = `
	CREATE TABLE IF NOT EXISTS schema_migrations (
		version     integer PRIMARY KEY,
		name        text NOT NULL,
		checksum    text NOT NULL,
		applied_at  timestamptz NOT NULL,
		duration_ms bigint NOT NULL,
		applied_by  text NOT NULL
	)`

// Applied is a migration that ran.
type Applied struct {
	// Version is the number of the migration.
	Version int `json:"version"`

	// Name is the name of its file.
	Name string `json:"name"`

	// Checksum is the SHA-256 of the file that ran.
	Checksum string `json:"checksum"`

	// AppliedAt is when it started.
	AppliedAt time.Time `json:"appliedAt"`

	// Duration is how long it took.
	Duration time.Duration `json:"duration"`

	// Binary is the version of the program that ran it.
	Binary string `json:"binary"`
}

// Status says how far a database is.
type Status struct {
	// Version is the highest migration that ran, and 0 for an empty database.
	Version int `json:"version"`

	// Needed is the highest migration this binary knows.
	Needed int `json:"needed"`

	// Applied are the migrations that ran, in order.
	Applied []Applied `json:"applied"`

	// Pending are the migrations this binary would run.
	Pending []Migration `json:"pending"`

	// Newer are the migrations that ran and that this binary doesn't know,
	// because a later version of the program ran them.
	Newer []Applied `json:"newer"`

	// Indexes are the indexes of partitioned tables that are still being
	// built. Queries work without them, more slowly.
	Indexes []IndexProgress `json:"indexes"`
}

// Reader is a connection, a pool or a transaction.
type Reader interface {
	Query(ctx context.Context, sql string, arguments ...any) (pgx.Rows, error)
}

// Status reads how far the database is, and fails when a migration that ran
// is not the one this binary contains.
func (runner *Runner) Status(ctx context.Context, connection Reader) (Status, humane.Error) {
	applied, readErr := readApplied(ctx, connection)
	if postgres, isPostgres := errors.AsType[*pgconn.PgError](readErr); isPostgres && postgres.Code == undefinedColumn {
		return Status{}, humane.Wrap(readErr, "The database comes from a development build from before the first release.",
			"Its tables can't be brought up to date. Remove the database and start with an empty one.")
	}

	if readErr != nil {
		return Status{}, humane.Wrap(readErr, "The migrations of the database could not be read.", advice)
	}

	status := Status{Needed: len(runner.migrations), Applied: []Applied{}, Pending: []Migration{}, Newer: []Applied{}, Indexes: []IndexProgress{}}

	for position, ran := range applied {
		if ran.Version != position+1 {
			return Status{}, humane.New(fmt.Sprintf("The database has migration %d and lacks migration %d.", ran.Version, position+1),
				"Somebody changed the table `schema_migrations` by hand. Restore the database from a backup, or find out which changes are missing.")
		}

		status.Version = ran.Version

		if ran.Version > len(runner.migrations) {
			status.Newer = append(status.Newer, ran)

			continue
		}

		if known := runner.migrations[position]; known.Checksum != ran.Checksum {
			return Status{}, humane.New(fmt.Sprintf("The migration %q of the database is not the %q of this binary.", ran.Name, known.Name),
				"A migration that was released never changes. Undo the change to the file and add a new migration instead.",
				"A database of a development build from before the first release can't be brought up to date. Remove it and start with an empty one.")
		}

		status.Applied = append(status.Applied, ran)
	}

	if status.Version < len(runner.migrations) {
		status.Pending = append(status.Pending, runner.migrations[status.Version:]...)
	}

	indexes, indexErr := unfinished(ctx, connection)
	if indexErr != nil {
		return Status{}, humane.Wrap(indexErr, "The indexes of the database could not be read.", advice)
	}

	status.Indexes = append(status.Indexes, indexes...)

	return status, nil
}

// readApplied returns nothing for a database without the table.
func readApplied(ctx context.Context, connection Reader) ([]Applied, error) {
	rows, queryErr := connection.Query(ctx, `
		SELECT version, name, checksum, applied_at, duration_ms, applied_by FROM schema_migrations ORDER BY version`)
	if queryErr != nil {
		return nil, missingIsEmpty(queryErr)
	}

	applied, collectErr := pgx.CollectRows(rows, func(found pgx.CollectableRow) (Applied, error) {
		var (
			ran    Applied
			millis int64
		)

		scanErr := found.Scan(&ran.Version, &ran.Name, &ran.Checksum, &ran.AppliedAt, &millis, &ran.Binary)
		ran.Duration = time.Duration(millis) * time.Millisecond

		return ran, scanErr
	})

	return applied, missingIsEmpty(collectErr)
}

func missingIsEmpty(failure error) error {
	if postgres, isPostgres := errors.AsType[*pgconn.PgError](failure); isPostgres && postgres.Code == undefinedTable {
		return nil
	}

	return failure
}
