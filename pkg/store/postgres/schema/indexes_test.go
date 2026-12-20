package schema_test

import (
	"strings"
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/store/postgres/schema"
)

const partitioned = `
	CREATE TABLE events (at timestamptz NOT NULL, id int NOT NULL, name text NOT NULL, PRIMARY KEY (at, id)) PARTITION BY RANGE (at);
	CREATE TABLE events_1 PARTITION OF events FOR VALUES FROM ('2026-01-01') TO ('2026-01-02');
	CREATE TABLE events_2 PARTITION OF events FOR VALUES FROM ('2026-01-02') TO ('2026-01-03');
	CREATE TABLE events_3 PARTITION OF events FOR VALUES FROM ('2026-01-03') TO ('2026-01-04');
	INSERT INTO events SELECT '2026-01-01'::timestamptz + number * interval '1 hour', number, 'name ' || number % 5 FROM generate_series(0, 71) AS number;`

// An index on a partitioned table is declared by a migration and built
// partition by partition afterwards, so that writes go on.
func TestIndexesOfPartitionedTables(t *testing.T) {
	t.Parallel()

	connection, other := database(t)
	scripts := map[string]string{
		"0001_first.sql": partitioned,
		"0002_index.sql": "CREATE INDEX events_by_name ON ONLY events (name) WHERE name <> '';\nCREATE UNIQUE INDEX events_by_id ON ONLY events (id, at);",
	}

	if _, upErr := schema.New(load(t, scripts)[:1]).Up(t.Context(), connection); upErr != nil {
		t.Fatal(upErr.Display())
	}

	// What an interrupted build leaves behind: a part that isn't valid.
	if _, breakErr := other.Exec(t.Context(), "CREATE UNIQUE INDEX CONCURRENTLY events_2_by_name ON events_2 (name)"); breakErr == nil {
		t.Fatal("the index with duplicates was built")
	}

	var lines []string

	runner := schema.New(load(t, scripts), schema.WithProgress(func(message string) { lines = append(lines, message) }))

	// Declared and not built yet, as after a migration that was interrupted.
	if _, declareErr := other.Exec(t.Context(), scripts["0002_index.sql"]); declareErr != nil {
		t.Fatal(declareErr)
	}

	waiting, statusErr := runner.Status(t.Context(), other)
	if statusErr != nil || len(waiting.Indexes) != 2 || waiting.Indexes[0].Built != 0 || waiting.Indexes[0].Partitions != 3 {
		t.Fatalf("status = %+v, %v", waiting.Indexes, statusErr)
	}

	if _, undoErr := other.Exec(t.Context(), "DROP INDEX events_by_name, events_by_id"); undoErr != nil {
		t.Fatal(undoErr)
	}

	if _, upErr := runner.Up(t.Context(), connection); upErr != nil {
		t.Fatal(upErr.Display())
	}

	var valid, parts int
	if scanErr := other.QueryRow(t.Context(), `
		SELECT (SELECT count(*) FROM pg_index WHERE indexrelid IN ('events_by_name'::regclass, 'events_by_id'::regclass) AND indisvalid),
		       (SELECT count(*) FROM pg_inherits JOIN pg_index ON indexrelid = inhrelid
		        WHERE inhparent IN ('events_by_name'::regclass, 'events_by_id'::regclass) AND indisvalid)`).Scan(&valid, &parts); scanErr != nil {
		t.Fatal(scanErr)
	}

	if valid != 2 || parts != 6 {
		t.Errorf("%d indexes are valid with %d parts, want 2 and 6", valid, parts)
	}

	done, doneErr := runner.Status(t.Context(), other)
	if doneErr != nil || len(done.Indexes) != 0 {
		t.Errorf("status = %+v, %v", done.Indexes, doneErr)
	}

	if progress := strings.Join(lines, "\n"); !strings.Contains(progress, "Building the index events_by_name, partition 3 of 3.") {
		t.Errorf("progress:\n%s", progress)
	}

	// A partition that comes later has its part from the start.
	if _, addErr := other.Exec(t.Context(), `
		CREATE TABLE events_4 (LIKE events INCLUDING ALL);
		ALTER TABLE events ATTACH PARTITION events_4 FOR VALUES FROM ('2026-01-04') TO ('2026-01-05')`); addErr != nil {
		t.Fatal(addErr)
	}

	if later, laterErr := runner.Status(t.Context(), other); laterErr != nil || len(later.Indexes) != 0 {
		t.Errorf("status with a new partition = %+v, %v", later.Indexes, laterErr)
	}
}
