package postgres

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	humane "github.com/sierrasoftworks/humane-errors-go"
)

const (
	// daysAhead is how many partitions exist before they are needed.
	daysAhead = 7

	// partitionPrefix comes before the day in a partition's name.
	partitionPrefix = "usage_events_"

	// partitionDay is the day in a partition's name.
	partitionDay = "20060102"

	// keepIngested is how long the IDs of stored events are remembered. A
	// worker that died is replaced within seconds, so this is plenty.
	keepIngested = 14 * 24 * time.Hour

	// keepWindows is how long the spend of closed windows is kept.
	keepWindows = 62 * 24 * time.Hour
)

func dayOf(at time.Time) time.Time {
	return at.UTC().Truncate(24 * time.Hour)
}

// ensurePartitions creates the partitions of the days that have none. The
// table is created first and attached then, because that doesn't stop
// requests that read or write other partitions.
func (database *Database) ensurePartitions(ctx context.Context, days []time.Time) error {
	missing, listErr := database.missingPartitions(ctx, days)
	if listErr != nil || len(missing) == 0 {
		return listErr
	}

	return database.transact(ctx, func(transaction pgx.Tx) error {
		if _, lockErr := transaction.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, lockPartition); lockErr != nil {
			return lockErr
		}

		for _, day := range missing {
			name := pgx.Identifier{partitionPrefix + day.Format(partitionDay)}.Sanitize()

			var exists bool
			if checkErr := transaction.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, name).Scan(&exists); checkErr != nil {
				return checkErr
			}

			if exists {
				continue // Another worker was faster.
			}

			// Names and bounds can't be parameters. Both come from a time.
			_, createErr := transaction.Exec(ctx, fmt.Sprintf(`
				CREATE TABLE %[1]s (LIKE usage_events INCLUDING ALL);
				ALTER TABLE usage_events ATTACH PARTITION %[1]s FOR VALUES FROM ('%[2]s') TO ('%[3]s')`,
				name, day.Format(time.RFC3339), day.AddDate(0, 0, 1).Format(time.RFC3339)))
			if createErr != nil {
				return createErr
			}
		}

		return nil
	})
}

func (database *Database) missingPartitions(ctx context.Context, days []time.Time) ([]time.Time, error) {
	days = slices.Clone(days)
	slices.SortFunc(days, time.Time.Compare)
	days = slices.CompactFunc(days, time.Time.Equal)

	names := make([]string, len(days))
	for index, day := range days {
		names[index] = partitionPrefix + day.Format(partitionDay)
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
		missing[index] = days[position]
	}

	return missing, collectErr
}

// Maintain implements store.Worker.
func (database *Database) Maintain(ctx context.Context, now time.Time, keep time.Duration) humane.Error {
	ahead := make([]time.Time, 0, daysAhead+1)
	for offset := range daysAhead + 1 {
		ahead = append(ahead, dayOf(now).AddDate(0, 0, offset))
	}

	if createErr := database.ensurePartitions(ctx, ahead); createErr != nil {
		return humane.Wrap(createErr, "The partitions of the next days could not be created.", "Check that the login owns the tables.", advice)
	}

	if dropErr := database.dropPartitions(ctx, now.Add(-keep)); dropErr != nil {
		return humane.Wrap(dropErr, "Old usage events could not be removed.", "This is tried again in the next run.", advice)
	}

	_, deleteErr := database.pool.Exec(ctx, `DELETE FROM ingested WHERE at < $1`, now.Add(-keepIngested))
	if deleteErr == nil {
		_, deleteErr = database.pool.Exec(ctx, `DELETE FROM sessions WHERE ended_at < $1`, now.Add(-keep))
	}

	if deleteErr == nil {
		_, deleteErr = database.pool.Exec(ctx, `DELETE FROM budget_charges WHERE window_end < $1`, now.Add(-keepWindows))
	}

	if deleteErr != nil {
		return humane.Wrap(deleteErr, "Old rows could not be removed.", "This is tried again in the next run.", advice)
	}

	return nil
}

// dropPartitions removes the days that ended before the given time. Dropping
// needs the whole table for a moment. It gives up after a few seconds
// instead of making everyone wait behind a long query.
func (database *Database) dropPartitions(ctx context.Context, before time.Time) error {
	rows, queryErr := database.pool.Query(ctx, `
		SELECT relname FROM pg_inherits JOIN pg_class ON pg_class.oid = inhrelid
		WHERE inhparent = 'usage_events'::regclass AND relname < $1
		ORDER BY relname`, partitionPrefix+dayOf(before).Format(partitionDay))
	if queryErr != nil {
		return queryErr
	}

	names, collectErr := pgx.CollectRows(rows, pgx.RowTo[string])
	if collectErr != nil {
		return collectErr
	}

	for _, name := range names {
		dropErr := database.transact(ctx, func(transaction pgx.Tx) error {
			_, execErr := transaction.Exec(ctx, `SET LOCAL lock_timeout = '3s'; DROP TABLE IF EXISTS `+pgx.Identifier{name}.Sanitize())

			return execErr
		})
		if dropErr != nil {
			return dropErr
		}
	}

	return nil
}
