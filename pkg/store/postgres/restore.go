package postgres

import (
	"context"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/metering/cost"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// restoredDays is how many daily totals the spend alerts need: two months.
const restoredDays = 62

// Restore implements store.Worker. All answers come from the same moment, so
// a grant can't appear without its window.
func (database *Database) Restore(ctx context.Context, now time.Time) (state.Restored, humane.Error) {
	var restored state.Restored

	readErr := pgx.BeginTxFunc(ctx, database.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(transaction pgx.Tx) error {
		spends, spendErr := database.openWindows(ctx, transaction, now)
		if spendErr != nil {
			return spendErr
		}

		blocked, blockErr := readMap(ctx, transaction, `SELECT user_id, reason FROM blocks`)
		if blockErr != nil {
			return blockErr
		}

		totals, totalErr := dailyTotals(ctx, transaction, now)
		restored = state.Restored{Spends: spends, Blocked: blocked, Totals: totals}

		return totalErr
	})
	if readErr != nil {
		return state.Restored{}, humane.Wrap(readErr, "The spend of the open windows could not be read.", "Requests stay refused or limited until it is restored.", advice)
	}

	return restored, nil
}

// openWindows returns what users spent in windows that haven't ended, with
// their grants. Someone can have a grant before they spent anything.
func (database *Database) openWindows(ctx context.Context, transaction pgx.Tx, now time.Time) ([]state.Spend, error) {
	rows, queryErr := transaction.Query(ctx, `
		SELECT user_id, budget, extract(epoch FROM window_start)::bigint, extract(epoch FROM window_end)::bigint,
		       sum(spent)::bigint, sum(granted)::bigint
		FROM (
			SELECT user_id, budget, window_start, window_end, spent_micros AS spent, 0 AS granted
			FROM budget_charges WHERE window_end > $1
			UNION ALL
			SELECT user_id, budget, window_start, window_end, 0, amount_micros
			FROM grants WHERE window_end > $1 AND revoked_at IS NULL
		) AS windows
		GROUP BY user_id, budget, window_start, window_end
		ORDER BY window_start, user_id, budget`, now)
	if queryErr != nil {
		return nil, queryErr
	}

	return pgx.CollectRows(rows, func(found pgx.CollectableRow) (state.Spend, error) {
		var spend state.Spend

		scanErr := found.Scan(&spend.User, &spend.Charge.Budget, &spend.Charge.Start, &spend.Charge.End, &spend.Spent, &spend.Granted)
		spend.Session = slices.Contains(database.sessionBudgets, spend.Charge.Budget)

		return spend, scanErr
	})
}

func readMap(ctx context.Context, transaction pgx.Tx, query string) (map[string]string, error) {
	rows, queryErr := transaction.Query(ctx, query)
	if queryErr != nil {
		return nil, queryErr
	}

	found := map[string]string{}

	var name, value string

	_, scanErr := pgx.ForEachRow(rows, []any{&name, &value}, func() error {
		found[name] = value

		return nil
	})

	return found, scanErr
}

func dailyTotals(ctx context.Context, transaction pgx.Tx, now time.Time) (map[string]cost.Micros, error) {
	rows, queryErr := transaction.Query(ctx, `
		SELECT to_char(hour AT TIME ZONE 'UTC', 'YYYY-MM-DD'), sum(cost_micros)::bigint
		FROM usage_hourly_models WHERE hour >= $1 GROUP BY 1`, dayOf(now).AddDate(0, 0, -restoredDays))
	if queryErr != nil {
		return nil, queryErr
	}

	totals := map[string]cost.Micros{}

	var (
		day   string
		total int64
	)

	_, scanErr := pgx.ForEachRow(rows, []any{&day, &total}, func() error {
		totals[day] = cost.Micros(total)

		return nil
	})

	return totals, scanErr
}
