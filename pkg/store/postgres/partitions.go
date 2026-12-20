package postgres

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	humane "github.com/sierrasoftworks/humane-errors-go"
)

const (
	// daysAhead and monthsAhead are how many partitions exist before they
	// are needed.
	daysAhead   = 7
	monthsAhead = 2

	// keepIngested is how long the IDs of stored events are remembered. A
	// worker that died is replaced within seconds, and Redis delivers its
	// events again within minutes, so this is plenty.
	keepIngested = 7 * 24 * time.Hour

	// keepWindows is how long the spend of closed windows is kept.
	keepWindows = 62 * 24 * time.Hour

	// dropTimeout is how long dropping a partition waits for the table. It
	// gives up instead of making everyone wait behind a long query.
	dropTimeout = "3s"
)

// period is the time one partition covers.
type period string

const (
	periodDay   period = "day"
	periodMonth period = "month"
)

// start returns the beginning of the partition a time is in.
func (covered period) start(at time.Time) time.Time {
	at = at.UTC()

	if covered == periodMonth {
		return time.Date(at.Year(), at.Month(), 1, 0, 0, 0, 0, time.UTC)
	}

	return at.Truncate(24 * time.Hour)
}

// next returns the beginning of the following partition.
func (covered period) next(start time.Time) time.Time {
	if covered == periodMonth {
		return start.AddDate(0, 1, 0)
	}

	return start.AddDate(0, 0, 1)
}

// suffix is the end of a partition's name.
func (covered period) suffix(start time.Time) string {
	if covered == periodMonth {
		return start.Format("200601")
	}

	return start.Format("20060102")
}

// series is a table that is split by time.
type series struct {
	table  string
	period period

	// millis is set for a table that is split by a number of milliseconds
	// instead of a time.
	millis bool
}

// The partitioned tables. A new one also needs `PARTITION BY RANGE` in its
// migration, and a line in Maintain.
var (
	eventSeries    = series{table: "usage_events", period: periodDay}
	ingestedSeries = series{table: "ingested", period: periodDay, millis: true}
	hourlySeries   = series{table: "usage_hourly", period: periodMonth}
	dailySeries    = series{table: "usage_daily", period: periodMonth}
)

func (split series) name(start time.Time) string {
	return split.table + "_" + split.period.suffix(start)
}

// bound writes a time the way the table is split. Names and bounds can't be
// parameters. Both come from a time.
func (split series) bound(at time.Time) string {
	if split.millis {
		return strconv.FormatInt(at.UnixMilli(), 10)
	}

	return "'" + at.Format(time.RFC3339) + "'"
}

func dayOf(at time.Time) time.Time {
	return periodDay.start(at)
}

// ensure creates the partitions of the given times that don't exist. Each is
// created as a table first and attached then, because that doesn't stop
// requests that read or write other partitions.
func (database *Database) ensure(ctx context.Context, split series, times []time.Time) error {
	missing, listErr := database.missing(ctx, split, times)
	if listErr != nil || len(missing) == 0 {
		return listErr
	}

	return database.transact(ctx, func(transaction pgx.Tx) error {
		if _, lockErr := transaction.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, lockPartition); lockErr != nil {
			return lockErr
		}

		for _, start := range missing {
			if createErr := create(ctx, transaction, split, start); createErr != nil {
				return createErr
			}
		}

		return nil
	})
}

func create(ctx context.Context, transaction pgx.Tx, split series, start time.Time) error {
	// The check reads the catalog itself. `to_regclass` answers from what
	// this connection remembers, and a connection that found the table
	// missing a moment ago keeps saying so while it waited for the lock.
	var exists bool

	checkErr := transaction.QueryRow(ctx, `
		SELECT EXISTS (SELECT FROM pg_class WHERE relname = $1 AND pg_table_is_visible(oid))`, split.name(start)).Scan(&exists)
	if checkErr != nil || exists {
		return checkErr // Another worker was faster.
	}

	_, createErr := transaction.Exec(ctx, fmt.Sprintf(`
		CREATE TABLE %[1]s (LIKE %[2]s INCLUDING ALL);
		ALTER TABLE %[2]s ATTACH PARTITION %[1]s FOR VALUES FROM (%[3]s) TO (%[4]s)`,
		pgx.Identifier{split.name(start)}.Sanitize(), pgx.Identifier{split.table}.Sanitize(), split.bound(start), split.bound(split.period.next(start))))

	return createErr
}

// missing returns the starts of the partitions that don't exist, in order.
func (database *Database) missing(ctx context.Context, split series, times []time.Time) ([]time.Time, error) {
	starts := make([]time.Time, len(times))
	for index, at := range times {
		starts[index] = split.period.start(at)
	}

	slices.SortFunc(starts, time.Time.Compare)
	starts = slices.CompactFunc(starts, time.Time.Equal)

	names := make([]string, len(starts))
	for index, start := range starts {
		names[index] = split.name(start)
	}

	rows, queryErr := database.pool.Query(ctx, `
		SELECT position - 1
		FROM unnest($1::text[]) WITH ORDINALITY AS wanted (name, position)
		WHERE to_regclass(quote_ident(name)) IS NULL
		ORDER BY position`, names)
	if queryErr != nil {
		return nil, queryErr
	}

	positions, collectErr := pgx.CollectRows(rows, pgx.RowTo[int])
	missing := make([]time.Time, len(positions))

	for index, position := range positions {
		missing[index] = starts[position]
	}

	return missing, collectErr
}

// ahead returns now and the starts of the partitions after it.
func (split series) ahead(now time.Time, count int) []time.Time {
	starts := make([]time.Time, 1, 1+count)
	starts[0] = split.period.start(now)

	for range count {
		starts = append(starts, split.period.next(starts[len(starts)-1]))
	}

	return starts
}

// Maintain implements store.Worker.
func (database *Database) Maintain(ctx context.Context, now time.Time, keep time.Duration) humane.Error {
	prepared := []struct {
		series
		count int
	}{
		{series: eventSeries, count: daysAhead}, {series: ingestedSeries, count: daysAhead},
		{series: hourlySeries, count: monthsAhead}, {series: dailySeries, count: monthsAhead},
	}

	for _, split := range prepared {
		if createErr := database.ensure(ctx, split.series, split.ahead(now, split.count)); createErr != nil {
			return humane.Wrap(createErr, fmt.Sprintf("The next partitions of %q could not be created.", split.table), "Check that the login owns the tables.", advice)
		}
	}

	// The totals stay. Only events and what belongs to them leave.
	dropErr := database.drop(ctx, eventSeries, now.Add(-keep))
	if dropErr == nil {
		dropErr = database.drop(ctx, ingestedSeries, now.Add(-keepIngested))
	}

	if dropErr != nil {
		return humane.Wrap(dropErr, "Old usage events could not be removed.", "This is tried again in the next run.", advice)
	}

	_, deleteErr := database.pool.Exec(ctx, `DELETE FROM sessions WHERE ended_at < $1`, now.Add(-keep))
	if deleteErr == nil {
		_, deleteErr = database.pool.Exec(ctx, `DELETE FROM budget_charges WHERE window_end < $1`, now.Add(-keepWindows))
	}

	// What the provider page reads is about the events, and leaves with them.
	for _, statement := range []string{
		`DELETE FROM health_minutes WHERE minute < $1`, `DELETE FROM failovers_hourly WHERE hour < $1`, `DELETE FROM breaks WHERE until < $1`, `DELETE FROM refusal_minutes WHERE minute < $1`,
	} {
		if deleteErr == nil {
			_, deleteErr = database.pool.Exec(ctx, statement, now.Add(-keep))
		}
	}

	if deleteErr != nil {
		return humane.Wrap(deleteErr, "Old rows could not be removed.", "This is tried again in the next run.", advice)
	}

	return nil
}

// drop removes the partitions that ended before the given time. Dropping
// needs the whole table for a moment.
func (database *Database) drop(ctx context.Context, split series, before time.Time) error {
	rows, queryErr := database.pool.Query(ctx, `
		SELECT relname FROM pg_inherits JOIN pg_class ON pg_class.oid = inhrelid
		WHERE inhparent = to_regclass($1) AND relname < $2
		ORDER BY relname`, pgx.Identifier{split.table}.Sanitize(), split.name(split.period.start(before)))
	if queryErr != nil {
		return queryErr
	}

	names, collectErr := pgx.CollectRows(rows, pgx.RowTo[string])
	if collectErr != nil {
		return collectErr
	}

	for _, name := range names {
		dropErr := database.transact(ctx, func(transaction pgx.Tx) error {
			_, execErr := transaction.Exec(ctx, `SET LOCAL lock_timeout = '`+dropTimeout+`'; DROP TABLE IF EXISTS `+pgx.Identifier{name}.Sanitize())

			return execErr
		})
		if dropErr != nil {
			return dropErr
		}
	}

	return nil
}
