package postgres

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/stop"
)

var _ stop.Stored = (*Database)(nil)

// Stops implements stop.Stored.
func (database *Database) Stops(ctx context.Context, now time.Time) ([]stop.Stop, humane.Error) {
	rows, queryErr := database.pool.Query(ctx, `
		SELECT kind, subject, scope, at, by_user, reason, until, coalesce((SELECT name FROM users WHERE users.id = by_user), '') FROM mcp_stops
		WHERE until IS NULL OR until > $1 ORDER BY kind, subject, scope`, now)
	if queryErr != nil {
		return nil, humane.Wrap(queryErr, "The MCP switches could not be read.", advice)
	}

	found, collectErr := pgx.CollectRows(rows, func(row pgx.CollectableRow) (stop.Stop, error) {
		var (
			item  stop.Stop
			until *time.Time
		)

		if scanErr := row.Scan(&item.Kind, &item.Subject, &item.Scope, &item.At, &item.By, &item.Reason, &until, &item.ByName); scanErr != nil {
			return item, scanErr
		}

		item.At = item.At.UTC()
		if until != nil {
			item.Until = until.UTC()
		}

		return item, nil
	})
	if collectErr != nil {
		return nil, humane.Wrap(collectErr, "The MCP switches could not be read.", advice)
	}

	return found, nil
}

// SetStop implements stop.Stored.
func (database *Database) SetStop(ctx context.Context, item stop.Stop, entry v1alpha1.AuditEntry) humane.Error {
	var until *time.Time
	if !item.Until.IsZero() {
		until = &item.Until
	}

	changeErr := database.transact(ctx, func(transaction pgx.Tx) error {
		_, setErr := transaction.Exec(ctx, `
			INSERT INTO mcp_stops (kind, subject, scope, at, by_user, reason, until) VALUES ($1, $2, $3, $4, $5, $6, $7)
			ON CONFLICT (kind, subject, scope) DO UPDATE SET at = excluded.at, by_user = excluded.by_user, reason = excluded.reason, until = excluded.until`,
			string(item.Kind), cleanText(item.Subject), cleanText(item.Scope), item.At, cleanText(item.By), cleanText(item.Reason), until)
		if setErr != nil {
			return setErr
		}

		return audit(ctx, transaction, entry)
	})
	if changeErr != nil {
		return humane.Wrap(changeErr, "The MCP switch could not be stored.", advice)
	}

	return nil
}

// LiftStop implements stop.Stored.
func (database *Database) LiftStop(ctx context.Context, item stop.Stop, entry v1alpha1.AuditEntry) (bool, humane.Error) {
	lifted := false

	changeErr := database.transact(ctx, func(transaction pgx.Tx) error {
		deleted, deleteErr := transaction.Exec(ctx, `DELETE FROM mcp_stops WHERE kind = $1 AND subject = $2 AND scope = $3`,
			string(item.Kind), cleanText(item.Subject), cleanText(item.Scope))
		if deleteErr != nil {
			return deleteErr
		}

		lifted = deleted.RowsAffected() > 0
		if !lifted {
			return nil
		}

		return audit(ctx, transaction, entry)
	})
	if changeErr != nil {
		return false, humane.Wrap(changeErr, "The MCP switch could not be stored.", advice)
	}

	return lifted, nil
}

// ExpireStops implements store.Worker.
func (database *Database) ExpireStops(ctx context.Context, now time.Time) humane.Error {
	if _, deleteErr := database.pool.Exec(ctx, `DELETE FROM mcp_stops WHERE until <= $1`, now); deleteErr != nil {
		return humane.Wrap(deleteErr, "MCP switches that have ended could not be deleted.", advice)
	}

	return nil
}
