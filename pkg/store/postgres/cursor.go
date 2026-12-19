package postgres

import (
	"context"

	"github.com/jackc/pgx/v5"
	humane "github.com/sierrasoftworks/humane-errors-go"
)

// maxNumbered bounds one round of numbering.
const maxNumbered = 10_000

// Number implements store.Worker.
//
// Transactions become visible in the order they commit, not in the order
// they started. If events got their number when they are stored, a poller
// could see number 7 before number 6 exists and never look for 6 again. So
// one transaction at a time numbers what is already visible. It holds the
// lock until its numbers are visible too.
func (database *Database) Number(ctx context.Context) (int64, humane.Error) {
	var numbered int64

	numberErr := database.transact(ctx, func(transaction pgx.Tx) error {
		numbered = 0

		var locked bool
		if lockErr := transaction.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock($1)`, lockNumber).Scan(&locked); lockErr != nil || !locked {
			return lockErr
		}

		// Both other kinds of join would read every partition completely.
		if _, planErr := transaction.Exec(ctx, `SET LOCAL enable_hashjoin = off; SET LOCAL enable_mergejoin = off`); planErr != nil {
			return planErr
		}

		return transaction.QueryRow(ctx, `
			WITH waiting AS MATERIALIZED (
				SELECT started_at, request_id FROM usage_events
				WHERE cursor IS NULL
				ORDER BY started_at, request_id
				LIMIT $1
				FOR UPDATE
			), numbered AS (
				SELECT started_at, request_id, row_number() OVER (ORDER BY started_at, request_id) AS position FROM waiting
			), stored AS (
				UPDATE usage_events AS event SET cursor = cursors.last + numbered.position
				FROM numbered, cursors
				WHERE event.started_at = numbered.started_at AND event.request_id = numbered.request_id
				RETURNING 1
			), raised AS (
				UPDATE cursors SET last = last + (SELECT count(*) FROM stored)
				RETURNING 1
			)
			SELECT count(*) FROM stored`, maxNumbered).Scan(&numbered)
	})
	if numberErr != nil {
		return 0, humane.Wrap(numberErr, "The stored events could not be numbered.", "Pollers see them once this works again.", advice)
	}

	return numbered, nil
}
