package postgres_test

import (
	"flag"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/spechtlabs/ai-gateway/pkg/store/postgres"
	"github.com/spechtlabs/ai-gateway/pkg/store/postgres/postgrestest"
)

var update = flag.Bool("update", false, "write the golden files again") //nolint:gochecknoglobals // A test flag.

// golden compares with a file under testdata, or writes it with -update.
func golden(t *testing.T, name, got string) {
	t.Helper()

	if *update {
		if writeErr := os.WriteFile("testdata/"+name, []byte(got), 0o600); writeErr != nil {
			t.Fatal(writeErr)
		}

		return
	}

	want, readErr := os.ReadFile("testdata/" + name)
	if readErr != nil {
		t.Fatal(readErr)
	}

	if got != string(want) {
		t.Errorf("testdata/%s is not what the code gives. Check the change, then run the test with -update.\ngot:\n%s", name, got)
	}
}

// A migration that was released never changes: a database that ran the old
// text and one that ran the new text would differ without anybody knowing.
// The file with the checksums makes such a change visible in a review. A
// new migration adds a line.
func TestMigrationsAreLocked(t *testing.T) {
	t.Parallel()

	migrations, loadErr := postgres.Migrations()
	if loadErr != nil {
		t.Fatal(loadErr.Display())
	}

	var lines strings.Builder
	for _, migration := range migrations {
		fmt.Fprintf(&lines, "%s %s\n", migration.Name, migration.Checksum)
	}

	golden(t, "migrations.lock", lines.String())
}

// The tables, columns and indexes after all migrations, in one file. A
// migration changes this file, and the review sees what it did.
func TestLayout(t *testing.T) {
	t.Parallel()

	settings, password := postgrestest.Empty(t)

	database, openErr := postgres.Open(t.Context(), settings, password)
	if openErr != nil {
		t.Fatal(openErr.Display())
	}
	defer database.Close()

	if migrateErr := database.Migrate(t.Context()); migrateErr != nil {
		t.Fatal(migrateErr.Display())
	}

	connection := postgrestest.Connect(t, settings)

	rows, queryErr := connection.Query(t.Context(), `
		SELECT line FROM (
			SELECT relname AS name, 0 AS part, 0 AS position,
			       'table ' || relname || coalesce(' partitioned by ' || pg_get_partkeydef(pg_class.oid), '') AS line
			FROM pg_class WHERE relnamespace = current_schema()::regnamespace AND relkind IN ('r', 'p')
			UNION ALL
			SELECT relname, 1, attnum,
			       '  ' || attname || ' ' || format_type(atttypid, atttypmod) || CASE WHEN attnotnull THEN ' not null' ELSE '' END ||
			       coalesce(' default ' || pg_get_expr(adbin, adrelid), '')
			FROM pg_attribute
			JOIN pg_class ON pg_class.oid = attrelid
			LEFT JOIN pg_attrdef ON adrelid = attrelid AND adnum = attnum
			WHERE relnamespace = current_schema()::regnamespace AND relkind IN ('r', 'p') AND attnum > 0 AND NOT attisdropped
			UNION ALL
			SELECT tablename, 2, 0, '  ' || regexp_replace(indexdef, ' ON (ONLY )?[a-z_]+\.', ' ON ')
			FROM pg_indexes WHERE schemaname = current_schema()
			UNION ALL
			SELECT relname, 3, 0, '  ' || conname || ' ' || pg_get_constraintdef(pg_constraint.oid)
			FROM pg_constraint JOIN pg_class ON pg_class.oid = conrelid
			WHERE relnamespace = current_schema()::regnamespace AND contype IN ('c', 'f')
		) AS described
		ORDER BY name, part, position, line`)
	if queryErr != nil {
		t.Fatal(queryErr)
	}

	lines, collectErr := pgx.CollectRows(rows, pgx.RowTo[string])
	if collectErr != nil {
		t.Fatal(collectErr)
	}

	golden(t, "layout.golden", strings.Join(lines, "\n")+"\n")
}
