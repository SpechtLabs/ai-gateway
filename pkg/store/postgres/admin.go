package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	"github.com/jackc/pgx/v5"
	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/store"
)

const (
	// maxGrants and maxReports bound lists without pages.
	maxGrants = 1000

	maxReports = 50
)

// Block implements store.Writer. A new reason replaces the old one.
func (database *Database) Block(ctx context.Context, user, reason string, entry v1alpha1.AuditEntry) humane.Error {
	return database.change(ctx, &entry, "The block could not be recorded.", `
		INSERT INTO blocks (user_id, reason, blocked_by, blocked_at) VALUES ($1, $2, $3, $4)
		ON CONFLICT (user_id) DO UPDATE SET
			reason = excluded.reason, blocked_by = excluded.blocked_by, blocked_at = excluded.blocked_at`,
		user, reason, entry.Actor, entry.At)
}

// Unblock implements store.Writer.
func (database *Database) Unblock(ctx context.Context, user string, entry v1alpha1.AuditEntry) humane.Error {
	return database.change(ctx, &entry, "The end of the block could not be recorded.", `DELETE FROM blocks WHERE user_id = $1`, user)
}

// AddGrant implements store.Writer.
func (database *Database) AddGrant(ctx context.Context, grant store.Grant, entry v1alpha1.AuditEntry) humane.Error {
	return database.change(ctx, &entry, "The grant could not be recorded.", `
		INSERT INTO grants (id, user_id, budget, amount_micros, window_start, window_end, reason, created_by, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
		grant.ID, grant.User, grant.Budget, grant.AmountMicros, grant.WindowStart, grant.ExpiresAt, grant.Reason, grant.CreatedBy, grant.CreatedAt)
}

// SaveShadowReport implements store.Writer.
func (database *Database) SaveShadowReport(ctx context.Context, report v1alpha1.ShadowReport, entry *v1alpha1.AuditEntry) humane.Error {
	return database.change(ctx, entry, "The shadow run could not be recorded.", `
		INSERT INTO shadow_reports (id, started_at, report) VALUES ($1, $2, $3)
		ON CONFLICT (id) DO UPDATE SET report = excluded.report`,
		report.Run.ID, report.Run.StartedAt, report)
}

// change runs one statement and records it in the audit log, both or none.
func (database *Database) change(ctx context.Context, entry *v1alpha1.AuditEntry, message, statement string, arguments ...any) humane.Error {
	changeErr := database.transact(ctx, func(transaction pgx.Tx) error {
		if _, execErr := transaction.Exec(ctx, statement, arguments...); execErr != nil {
			return execErr
		}

		if entry == nil {
			return nil
		}

		return audit(ctx, transaction, *entry)
	})
	if changeErr != nil {
		return humane.Wrap(changeErr, message, advice)
	}

	return nil
}

func audit(ctx context.Context, transaction pgx.Tx, entry v1alpha1.AuditEntry) error {
	details := entry.Details
	if details == nil {
		details = map[string]string{}
	}

	_, insertErr := transaction.Exec(ctx, `INSERT INTO audit_log (at, actor, action, target, details) VALUES ($1, $2, $3, $4, $5)`,
		entry.At, entry.Actor, entry.Action, entry.Target, details)

	return insertErr
}

const selectGrant = `
	SELECT id, user_id, budget, amount_micros, window_start, window_end, reason, created_by, created_at
	FROM grants WHERE revoked_at IS NULL `

func scanGrant(found pgx.CollectableRow) (store.Grant, error) {
	var grant store.Grant

	scanErr := found.Scan(&grant.ID, &grant.User, &grant.Budget, &grant.AmountMicros, &grant.WindowStart, &grant.ExpiresAt,
		&grant.Reason, &grant.CreatedBy, &grant.CreatedAt)

	return grant, scanErr
}

// RevokeGrant implements store.Writer. It runs once, without transact,
// because apply changes something outside of Postgres. The lock on the row
// keeps two admins from taking the same money back twice.
func (database *Database) RevokeGrant(ctx context.Context, identifier string, entry v1alpha1.AuditEntry, apply func(store.Grant) humane.Error) humane.Error {
	var applyErr humane.Error

	revokeErr := pgx.BeginFunc(ctx, database.pool, func(transaction pgx.Tx) error {
		grant, recordErr := endGrant(ctx, transaction, identifier, entry)
		if recordErr != nil {
			return recordErr
		}

		applyErr = apply(grant)

		return applyErr
	})
	if errors.Is(revokeErr, pgx.ErrNoRows) {
		return notFound("There is no such grant.", "Reload the list. Somebody else may have removed it.")
	}

	if applyErr != nil {
		return applyErr
	}

	if revokeErr != nil {
		return humane.Wrap(revokeErr, "The end of the grant could not be recorded.", advice)
	}

	return nil
}

// endGrant marks a grant as taken back and returns it.
func endGrant(ctx context.Context, transaction pgx.Tx, identifier string, entry v1alpha1.AuditEntry) (store.Grant, error) {
	rows, queryErr := transaction.Query(ctx, selectGrant+`AND id = $1 FOR UPDATE`, identifier)
	if queryErr != nil {
		return store.Grant{}, queryErr
	}

	grant, readErr := pgx.CollectExactlyOneRow(rows, scanGrant)
	if readErr != nil {
		return store.Grant{}, readErr
	}

	if _, updateErr := transaction.Exec(ctx, `UPDATE grants SET revoked_at = $2 WHERE id = $1`, identifier, entry.At); updateErr != nil {
		return store.Grant{}, updateErr
	}

	entry.Target = grant.User
	entry.Details = map[string]string{"grant": grant.ID, "budget": grant.Budget, "amountMicros": strconv.FormatInt(grant.AmountMicros, 10)}

	return grant, audit(ctx, transaction, entry)
}

// Grants implements store.Reader.
func (database *Database) Grants(ctx context.Context) ([]v1alpha1.Grant, humane.Error) {
	rows, queryErr := database.pool.Query(ctx, selectGrant+`ORDER BY created_at DESC, id LIMIT $1`, maxGrants)
	if queryErr != nil {
		return nil, humane.Wrap(queryErr, "The grants could not be read.", advice)
	}

	grants, collectErr := pgx.CollectRows(rows, func(found pgx.CollectableRow) (v1alpha1.Grant, error) {
		grant, scanErr := scanGrant(found)

		return grant.Grant, scanErr
	})
	if collectErr != nil {
		return nil, humane.Wrap(collectErr, "The grants could not be read.", advice)
	}

	return grants, nil
}

// Audit implements store.Reader.
func (database *Database) Audit(ctx context.Context, page string) (v1alpha1.AuditList, humane.Error) {
	after, pageErr := decodePage(page, 1)
	if pageErr != nil {
		return v1alpha1.AuditList{}, pageErr
	}

	where := &conditions{}

	if after != nil {
		number, parseErr := strconv.ParseInt(after[0], 10, 64)
		if parseErr != nil {
			return v1alpha1.AuditList{}, invalidPage()
		}

		where.add(`id < %s`, number)
	}

	var last int64

	rows, queryErr := database.pool.Query(ctx, `SELECT id, at, actor, action, target, details FROM audit_log `+where.sql()+
		fmt.Sprintf(` ORDER BY id DESC LIMIT %d`, pageSize+1), where.arguments...)
	if queryErr != nil {
		return v1alpha1.AuditList{}, humane.Wrap(queryErr, "The audit log could not be read.", advice)
	}

	list := v1alpha1.AuditList{Items: []v1alpha1.AuditEntry{}}

	entries, collectErr := pgx.CollectRows(rows, func(found pgx.CollectableRow) (v1alpha1.AuditEntry, error) {
		var (
			entry      v1alpha1.AuditEntry
			identifier int64
		)

		scanErr := found.Scan(&identifier, &entry.At, &entry.Actor, &entry.Action, &entry.Target, &entry.Details)

		if len(list.Items) < pageSize {
			list.Items = append(list.Items, entry)
			last = identifier
		}

		return entry, scanErr
	})
	if collectErr != nil {
		return v1alpha1.AuditList{}, humane.Wrap(collectErr, "The audit log could not be read.", advice)
	}

	if len(entries) > pageSize {
		list.NextPage = encodePage(strconv.FormatInt(last, 10))
	}

	return list, nil
}

// ShadowReports implements store.Reader.
func (database *Database) ShadowReports(ctx context.Context) ([]v1alpha1.ShadowReport, humane.Error) {
	rows, queryErr := database.pool.Query(ctx, `SELECT report FROM shadow_reports ORDER BY started_at DESC LIMIT $1`, maxReports)
	if queryErr != nil {
		return nil, humane.Wrap(queryErr, "The shadow runs could not be read.", advice)
	}

	reports, collectErr := pgx.CollectRows(rows, func(found pgx.CollectableRow) (v1alpha1.ShadowReport, error) {
		var (
			report  v1alpha1.ShadowReport
			encoded []byte
		)

		if scanErr := found.Scan(&encoded); scanErr != nil {
			return report, scanErr
		}

		decodeErr := json.Unmarshal(encoded, &report)

		return report, decodeErr
	})
	if collectErr != nil {
		return nil, humane.Wrap(collectErr, "The shadow runs could not be read.", advice)
	}

	return reports, nil
}
