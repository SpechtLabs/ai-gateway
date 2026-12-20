package schema_test

import (
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/spechtlabs/ai-gateway/pkg/store/postgres/postgrestest"
	"github.com/spechtlabs/ai-gateway/pkg/store/postgres/schema"
)

// load reads migrations that are given by name.
func load(t *testing.T, scripts map[string]string) []schema.Migration {
	t.Helper()

	files := fstest.MapFS{}
	for name, script := range scripts {
		files["m/"+name] = file(script)
	}

	migrations, loadErr := schema.Load(files, "m")
	if loadErr != nil {
		t.Fatal(loadErr.Display())
	}

	return migrations
}

// database returns two connections to an empty database.
func database(t *testing.T) (*pgx.Conn, *pgx.Conn) {
	t.Helper()

	settings, _ := postgrestest.Empty(t)

	return postgrestest.Connect(t, settings), postgrestest.Connect(t, settings)
}

func exists(t *testing.T, connection *pgx.Conn, name string) bool {
	t.Helper()

	var found bool
	if scanErr := connection.QueryRow(t.Context(), `SELECT to_regclass($1) IS NOT NULL`, name).Scan(&found); scanErr != nil {
		t.Fatal(scanErr)
	}

	return found
}

func TestUp(t *testing.T) {
	t.Parallel()

	connection, other := database(t)
	first := map[string]string{"0001_first.sql": "CREATE TABLE a (id int PRIMARY KEY);"}
	both := map[string]string{"0001_first.sql": first["0001_first.sql"], "0002_second.sql": "CREATE TABLE b (id int); INSERT INTO b VALUES (1);"}

	empty, statusErr := schema.New(load(t, both)).Status(t.Context(), connection)
	if statusErr != nil || empty.Version != 0 || empty.Needed != 2 || len(empty.Pending) != 2 {
		t.Fatalf("status of an empty database = %+v, %v", empty, statusErr)
	}

	ran, upErr := schema.New(load(t, first), schema.WithBinary("v1")).Up(t.Context(), connection)
	if upErr != nil || len(ran) != 1 || ran[0].Name != "0001_first.sql" {
		t.Fatalf("first run = %+v, %v", ran, upErr)
	}

	// Two at once: one applies the second migration, the other finds it done.
	var (
		running sync.WaitGroup
		applied sync.Map
	)

	for _, used := range []*pgx.Conn{connection, other} {
		running.Go(func() {
			done, concurrentErr := schema.New(load(t, both), schema.WithBinary("v2")).Up(t.Context(), used)
			if concurrentErr != nil {
				t.Error(concurrentErr.Display())
			}

			for _, migration := range done {
				if _, twice := applied.LoadOrStore(migration.Version, true); twice {
					t.Errorf("migration %d ran twice", migration.Version)
				}
			}
		})
	}

	running.Wait()

	status, statusErr := schema.New(load(t, both)).Status(t.Context(), connection)
	if statusErr != nil || status.Version != 2 || len(status.Applied) != 2 || len(status.Pending) != 0 || status.Applied[0].Binary != "v1" || status.Applied[1].Binary != "v2" {
		t.Errorf("status = %+v, %v", status, statusErr)
	}

	// The old binary of a rollout finds a newer database, and leaves it alone.
	old := schema.New(load(t, first))

	behind, behindErr := old.Status(t.Context(), connection)
	if behindErr != nil || len(behind.Newer) != 1 || len(behind.Pending) != 0 {
		t.Errorf("status of the old binary = %+v, %v", behind, behindErr)
	}

	if again, againErr := old.Up(t.Context(), connection); againErr != nil || len(again) != 0 {
		t.Errorf("the old binary ran %+v, %v", again, againErr)
	}
}

func TestAChangedMigrationIsRefused(t *testing.T) {
	t.Parallel()

	connection, _ := database(t)

	if _, upErr := schema.New(load(t, map[string]string{"0001_first.sql": "CREATE TABLE a (id int);"})).Up(t.Context(), connection); upErr != nil {
		t.Fatal(upErr.Display())
	}

	changed := schema.New(load(t, map[string]string{"0001_first.sql": "CREATE TABLE a (id bigint);"}))

	if _, upErr := changed.Up(t.Context(), connection); upErr == nil || !strings.Contains(upErr.Display(), "never changes") {
		t.Errorf("error = %v", upErr)
	}
}

func TestAFailedMigrationChangesNothing(t *testing.T) {
	t.Parallel()

	connection, _ := database(t)
	runner := schema.New(load(t, map[string]string{
		"0001_first.sql":  "CREATE TABLE a (id int);",
		"0002_broken.sql": "CREATE TABLE b (id int); SELECT 1 / 0;",
		"0003_third.sql":  "CREATE TABLE c (id int);",
	}))

	ran, upErr := runner.Up(t.Context(), connection)
	if upErr == nil || !strings.Contains(upErr.Display(), "0002_broken.sql") || len(ran) != 1 {
		t.Fatalf("ran %+v, %v", ran, upErr)
	}

	if !exists(t, connection, "a") || exists(t, connection, "b") || exists(t, connection, "c") {
		t.Error("the failed migration left something, or a later one ran")
	}

	status, statusErr := runner.Status(t.Context(), connection)
	if statusErr != nil || status.Version != 1 || len(status.Pending) != 2 {
		t.Errorf("status = %+v, %v", status, statusErr)
	}
}

func TestOutsideOfATransaction(t *testing.T) {
	t.Parallel()

	connection, _ := database(t)
	runner := schema.New(load(t, map[string]string{
		"0001_first.sql": "CREATE TABLE a (id int);",
		// Postgres refuses this statement inside of a transaction.
		"0002_index.sql": "-- aigw:no-transaction\nCREATE INDEX CONCURRENTLY IF NOT EXISTS a_by_id ON a (id);\nCREATE INDEX CONCURRENTLY IF NOT EXISTS a_again ON a (id);",
	}))

	if _, upErr := runner.Up(t.Context(), connection); upErr != nil {
		t.Fatal(upErr.Display())
	}

	if !exists(t, connection, "a_by_id") || !exists(t, connection, "a_again") {
		t.Error("an index is missing")
	}
}

// A change waits for its table at most a moment. Otherwise every query that
// comes after it would wait behind it.
func TestABusyTable(t *testing.T) {
	t.Parallel()

	connection, other := database(t)
	scripts := map[string]string{"0001_first.sql": "CREATE TABLE a (id int);", "0002_column.sql": "ALTER TABLE a ADD COLUMN name text;"}

	if _, upErr := schema.New(load(t, scripts)[:1]).Up(t.Context(), connection); upErr != nil {
		t.Fatal(upErr.Display())
	}

	holder, beginErr := other.Begin(t.Context())
	if beginErr != nil {
		t.Fatal(beginErr)
	}

	if _, lockErr := holder.Exec(t.Context(), "LOCK TABLE a IN ACCESS SHARE MODE"); lockErr != nil {
		t.Fatal(lockErr)
	}

	var (
		lines   []string
		release sync.Once
	)

	// The table gets free when the migration has given up once.
	runner := schema.New(load(t, scripts), schema.WithLockTimeout(50*time.Millisecond), schema.WithPause(10*time.Millisecond),
		schema.WithProgress(func(message string) {
			lines = append(lines, message)

			if strings.Contains(message, "waits for a table") {
				release.Do(func() { _ = holder.Rollback(t.Context()) })
			}
		}))

	ran, upErr := runner.Up(t.Context(), connection)
	if upErr != nil || len(ran) != 1 {
		t.Fatalf("ran %+v, %v", ran, upErr)
	}

	if progress := strings.Join(lines, "\n"); !strings.Contains(progress, "try 1 of") || !strings.Contains(progress, "Applied 0002_column.sql") {
		t.Errorf("progress:\n%s", progress)
	}
}

func TestATableThatStaysBusy(t *testing.T) {
	t.Parallel()

	connection, other := database(t)
	scripts := map[string]string{"0001_first.sql": "CREATE TABLE a (id int);", "0002_column.sql": "ALTER TABLE a ADD COLUMN name text;"}

	if _, upErr := schema.New(load(t, scripts)[:1]).Up(t.Context(), connection); upErr != nil {
		t.Fatal(upErr.Display())
	}

	holder, beginErr := other.Begin(t.Context())
	if beginErr != nil {
		t.Fatal(beginErr)
	}

	defer func() { _ = holder.Rollback(t.Context()) }()

	if _, lockErr := holder.Exec(t.Context(), "LOCK TABLE a IN ACCESS SHARE MODE"); lockErr != nil {
		t.Fatal(lockErr)
	}

	runner := schema.New(load(t, scripts), schema.WithLockTimeout(20*time.Millisecond), schema.WithPause(time.Millisecond))

	if _, upErr := runner.Up(t.Context(), connection); upErr == nil || !strings.Contains(upErr.Display(), "pg_stat_activity") {
		t.Errorf("error = %v", upErr)
	}
}
