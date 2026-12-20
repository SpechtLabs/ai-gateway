package schema

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	humane "github.com/sierrasoftworks/humane-errors-go"
)

// A new index on a partitioned table would lock out every write until it is
// built. So a migration only declares it, which takes no time:
//
//	CREATE INDEX usage_events_by_model ON ONLY usage_events (model);
//
// Postgres marks such an index as not valid until every partition has its
// part. finishIndexes builds the parts one partition at a time with
// `CREATE INDEX CONCURRENTLY`, which lets reads and writes go on. It can be
// interrupted and run again. Partitions that are created meanwhile get their
// part at once, since they are made like the table.

// maxName is the longest name Postgres keeps.
const maxName = 63

// IndexProgress is an index of a partitioned table that isn't complete.
type IndexProgress struct {
	// Name is the name of the index.
	Name string `json:"name"`

	// Table is the partitioned table.
	Table string `json:"table"`

	// Built is the number of partitions that have their part.
	Built int `json:"built"`

	// Partitions is the number of partitions.
	Partitions int `json:"partitions"`
}

// unfinished lists the indexes of partitioned tables that some partition
// has no part of.
func unfinished(ctx context.Context, connection Reader) ([]IndexProgress, error) {
	rows, queryErr := connection.Query(ctx, `
		SELECT whole.relname, owner.relname,
		       (SELECT count(*) FROM pg_inherits AS part JOIN pg_index AS built ON built.indexrelid = part.inhrelid
		        WHERE part.inhparent = whole.oid AND built.indisvalid),
		       (SELECT count(*) FROM pg_inherits WHERE inhparent = owner.oid)
		FROM pg_index AS declared
		JOIN pg_class AS whole ON whole.oid = declared.indexrelid
		JOIN pg_class AS owner ON owner.oid = declared.indrelid
		WHERE whole.relkind = 'I' AND NOT declared.indisvalid AND whole.relnamespace = current_schema()::regnamespace
		ORDER BY owner.relname, whole.relname`)
	if queryErr != nil {
		return nil, queryErr
	}

	return pgx.CollectRows(rows, func(found pgx.CollectableRow) (IndexProgress, error) {
		var progress IndexProgress

		scanErr := found.Scan(&progress.Name, &progress.Table, &progress.Built, &progress.Partitions)

		return progress, scanErr
	})
}

// finishIndexes builds the missing parts of every incomplete index.
func (runner *Runner) finishIndexes(ctx context.Context, connection *pgx.Conn) humane.Error {
	indexes, listErr := unfinished(ctx, connection)
	if listErr != nil {
		return humane.Wrap(listErr, "The indexes of the database could not be read.", advice)
	}

	if len(indexes) == 0 {
		return nil
	}

	// Building an index takes as long as it takes.
	if _, limitErr := connection.Exec(ctx, "SET statement_timeout = 0"); limitErr != nil {
		return humane.Wrap(limitErr, "The time limit of Postgres could not be lifted.", advice)
	}

	defer func() { _, _ = connection.Exec(context.WithoutCancel(ctx), "RESET statement_timeout") }()

	for _, index := range indexes {
		if buildErr := runner.finishIndex(ctx, connection, index); buildErr != nil {
			return humane.Wrap(buildErr, fmt.Sprintf("The index %q could not be completed.", index.Name),
				"Queries work without it, more slowly. Run the migration again: it goes on where it stopped.", advice)
		}
	}

	return nil
}

func (runner *Runner) finishIndex(ctx context.Context, connection *pgx.Conn, index IndexProgress) error {
	var definition string
	if readErr := connection.QueryRow(ctx, `SELECT pg_get_indexdef(to_regclass($1))`, quote(index.Name)).Scan(&definition); readErr != nil {
		return readErr
	}

	rows, queryErr := connection.Query(ctx, `
		SELECT partition.relname
		FROM pg_inherits AS member JOIN pg_class AS partition ON partition.oid = member.inhrelid
		WHERE member.inhparent = to_regclass($1) AND NOT EXISTS (
			SELECT FROM pg_inherits AS part JOIN pg_index AS built ON built.indexrelid = part.inhrelid
			WHERE part.inhparent = to_regclass($2) AND built.indrelid = partition.oid)
		ORDER BY partition.relname DESC`, quote(index.Table), quote(index.Name))
	if queryErr != nil {
		return queryErr
	}

	// The newest partitions come first: people look at those.
	missing, collectErr := pgx.CollectRows(rows, pgx.RowTo[string])
	if collectErr != nil {
		return collectErr
	}

	for position, partition := range missing {
		runner.progress(fmt.Sprintf("Building the index %s, partition %d of %d.", index.Name, index.Built+position+1, index.Partitions))

		if buildErr := build(ctx, connection, index, partition, definition); buildErr != nil && !gone(buildErr) {
			return buildErr
		}
	}

	return nil
}

// build creates the part of one partition and joins it to the index.
func build(ctx context.Context, connection *pgx.Conn, index IndexProgress, partition, definition string) error {
	part := partName(index, partition)

	// A build that was interrupted leaves a part that isn't valid.
	var broken bool
	if checkErr := connection.QueryRow(ctx, `
		SELECT EXISTS (SELECT FROM pg_index WHERE indexrelid = to_regclass($1) AND NOT indisvalid)`, quote(part)).Scan(&broken); checkErr != nil {
		return checkErr
	}

	if broken {
		if _, dropErr := connection.Exec(ctx, "DROP INDEX CONCURRENTLY IF EXISTS "+quote(part)); dropErr != nil {
			return dropErr
		}
	}

	statement, definitionErr := partDefinition(definition, part, partition)
	if definitionErr != nil {
		return definitionErr
	}

	if _, createErr := connection.Exec(ctx, statement); createErr != nil {
		return createErr
	}

	_, attachErr := connection.Exec(ctx, fmt.Sprintf("ALTER INDEX %s ATTACH PARTITION %s", quote(index.Name), quote(part)))

	return attachErr
}

// partName is the name of the index of one partition: the name of the
// partition, and what the index is called beyond its table.
func partName(index IndexProgress, partition string) string {
	name := partition + "_" + strings.TrimPrefix(strings.TrimPrefix(index.Name, index.Table), "_")
	if len(name) > maxName {
		name = name[:maxName]
	}

	return name
}

// partDefinition turns the definition of the whole index, as Postgres prints
// it, into the statement that builds one part:
//
//	CREATE INDEX name ON ONLY public.table USING btree (column) WHERE …
func partDefinition(definition, part, partition string) (string, error) {
	head, columns, found := strings.Cut(definition, " USING ")
	if !found || !strings.HasPrefix(head, "CREATE ") {
		return "", errors.New("Postgres printed an index definition of an unknown form: " + definition) //nolint:golint-sl,nolintlint // The caller wraps it with advice.
	}

	kind := "INDEX"
	if strings.HasPrefix(head, "CREATE UNIQUE ") {
		kind = "UNIQUE INDEX"
	}

	return fmt.Sprintf("CREATE %s CONCURRENTLY IF NOT EXISTS %s ON %s USING %s", kind, quote(part), quote(partition), columns), nil
}

// gone reports whether the partition was removed meanwhile, which the worker
// does with the oldest ones.
func gone(failure error) bool {
	postgres, isPostgres := errors.AsType[*pgconn.PgError](failure)

	return isPostgres && postgres.Code == undefinedTable
}

func quote(name string) string {
	return pgx.Identifier{name}.Sanitize()
}
