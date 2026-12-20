//go:build scale

package postgres_test

import (
	"cmp"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// The size of the generated data, which the environment can change.
const (
	scaleDays    = 90
	scaleRows    = 550_000
	scaleWorkers = 6
)

func scaleNumber(t *testing.T, name string, fallback int) int {
	t.Helper()

	number, parseErr := strconv.Atoi(cmp.Or(os.Getenv(name), strconv.Itoa(fallback)))
	if parseErr != nil || number < 1 {
		t.Fatalf("%s must be a number above 0", name)
	}

	return number
}

// TestScaleLoad fills an empty database with usage events, and with the
// totals the worker would have kept for them. `mise run db:scale:load` runs
// it. With the defaults it writes 50 million events of 90 days, which takes
// about 25 GB and half an hour.
func TestScaleLoad(t *testing.T) {
	database, connection := scaleDatabase(t)
	days, rows := scaleNumber(t, "AIGW_SCALE_DAYS", scaleDays), scaleNumber(t, "AIGW_SCALE_ROWS", scaleRows)

	if migrateErr := database.Migrate(t.Context()); migrateErr != nil {
		t.Fatal(migrateErr.Display())
	}

	var filled bool
	if scanErr := connection.QueryRow(t.Context(), `SELECT EXISTS (SELECT FROM usage_events)`).Scan(&filled); scanErr != nil || filled {
		t.Fatalf("the database has events already, remove it with `mise run db:scale:down`: %v", scanErr)
	}

	today := time.Now().UTC().Truncate(24 * time.Hour)
	starts := make([]time.Time, days)

	for index := range starts {
		starts[index] = today.AddDate(0, 0, index-days+1)
	}

	if prepareErr := database.Prepare(t.Context(), starts); prepareErr != nil {
		t.Fatal(prepareErr)
	}

	events, totals := scaleScript(t, "events.sql"), strings.Split(scaleScript(t, "totals.sql"), ";\n\n")

	scaleEach(t, connection.Config(), starts, func(worker *pgx.Conn, index int, start time.Time) error {
		if _, eventErr := worker.Exec(t.Context(), events, start, rows, index*rows); eventErr != nil {
			return eventErr
		}

		for _, total := range totals {
			if _, totalErr := worker.Exec(t.Context(), total, start); totalErr != nil {
				return totalErr
			}
		}

		t.Logf("%s is loaded", start.Format(time.DateOnly))

		return nil
	})

	for _, statement := range []string{
		`INSERT INTO users
		 SELECT user_id, max(user_name), (SELECT groups FROM usage_daily WHERE usage_daily.user_id = sessions.user_id LIMIT 1), min(started_at), max(ended_at)
		 FROM sessions GROUP BY user_id`,
		`UPDATE cursors SET last = (SELECT max(cursor) FROM usage_events)`,
		`ANALYZE`,
	} {
		if _, execErr := connection.Exec(t.Context(), statement); execErr != nil {
			t.Fatal(execErr)
		}
	}
}

func scaleScript(t *testing.T, name string) string {
	t.Helper()

	content, readErr := os.ReadFile("testdata/scale/" + name)
	if readErr != nil {
		t.Fatal(readErr)
	}

	return string(content)
}

// scaleEach runs the work for every day, a few days at a time.
func scaleEach(t *testing.T, settings *pgx.ConnConfig, starts []time.Time, work func(worker *pgx.Conn, index int, start time.Time) error) {
	t.Helper()

	var running sync.WaitGroup

	next := make(chan int)

	for range scaleNumber(t, "AIGW_SCALE_WORKERS", scaleWorkers) {
		running.Go(func() {
			worker, connectErr := pgx.ConnectConfig(t.Context(), settings)
			if connectErr != nil {
				t.Error(connectErr)

				return
			}
			defer func() { _ = worker.Close(t.Context()) }()

			for index := range next {
				if workErr := work(worker, index, starts[index]); workErr != nil {
					t.Errorf("%s: %v", starts[index].Format(time.DateOnly), workErr)
				}
			}
		})
	}

	for index := range starts {
		next <- index
	}

	close(next)
	running.Wait()
}
