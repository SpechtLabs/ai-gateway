package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/id"
	"github.com/spechtlabs/ai-gateway/pkg/state"
	"github.com/spechtlabs/ai-gateway/pkg/store"
)

// SaveDenials implements store.Worker. Storing the same one twice changes
// nothing. A record that comes again with a count of the refusals after it
// adds that count and nothing else.
func (database *Database) SaveDenials(ctx context.Context, denials []state.Denial) humane.Error {
	batch := &pgx.Batch{}

	for _, denial := range denials {
		encoded, encodeErr := json.Marshal(denial)
		if encodeErr != nil {
			return humane.Wrap(encodeErr, "A refusal could not be written.", "Report this as a bug.")
		}

		// The name of the model is the client's own text, and jsonb keeps
		// no zero byte.
		batch.Queue(`
			INSERT INTO refused_requests (request_id, at, user_id, record, more) VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (request_id) DO UPDATE SET more = greatest(refused_requests.more, excluded.more)`,
			storedID(denial.RequestID, denial.At), denial.At, cleanText(denial.User), strings.ReplaceAll(string(encoded), `\u0000`, ""), denial.More)
	}

	if saveErr := database.pool.SendBatch(ctx, batch).Close(); saveErr != nil {
		return humane.Wrap(saveErr, "The refusals could not be stored.", advice)
	}

	return nil
}

// ExpireDenials implements store.Worker.
func (database *Database) ExpireDenials(ctx context.Context, before time.Time) humane.Error {
	for ctx.Err() == nil {
		deleted, deleteErr := database.pool.Exec(ctx, `
			DELETE FROM refused_requests WHERE request_id IN (
				SELECT request_id FROM refused_requests WHERE at < $1 ORDER BY at LIMIT $2)`, before, expireBatch)
		if deleteErr != nil {
			return humane.Wrap(deleteErr, "Old refusals could not be deleted.", advice)
		}

		if deleted.RowsAffected() < expireBatch {
			return nil
		}
	}

	return nil
}

// Denial implements store.Reader.
func (database *Database) Denial(ctx context.Context, requestID string) (state.Denial, humane.Error) {
	missing := notFound("There is no such request.", "Check the request ID. A refused request is kept for `store.keepRefusals`, and only the first few of a person in a minute.")

	parsed, parseErr := uuid.Parse(requestID)
	if parseErr != nil {
		return state.Denial{}, missing
	}

	var (
		record []byte
		more   int
	)

	scanErr := database.pool.QueryRow(ctx, `SELECT record, more FROM refused_requests WHERE request_id = $1`, parsed.String()).Scan(&record, &more)
	if errors.Is(scanErr, pgx.ErrNoRows) {
		return state.Denial{}, missing
	}

	if scanErr != nil {
		return state.Denial{}, humane.Wrap(scanErr, "The refused request could not be read.", advice)
	}

	var denial state.Denial
	if decodeErr := json.Unmarshal(record, &denial); decodeErr != nil {
		return state.Denial{}, humane.Wrap(decodeErr, "The record of the refused request is damaged.", advice)
	}

	denial.More = more

	return denial, nil
}

// Denials implements store.Reader.
func (database *Database) Denials(ctx context.Context, filter store.DenialFilter) (store.DenialPage, humane.Error) {
	after, pageErr := decodePage(filter.Page, 2) //nolint:mnd // A time and an ID.
	if pageErr != nil {
		return store.DenialPage{}, pageErr
	}

	where := &conditions{}

	if filter.User != "" {
		where.add(`user_id = %s`, filter.User)
	}

	if !filter.From.IsZero() {
		where.add(`at >= %s`, filter.From)
	}

	if !filter.To.IsZero() {
		where.add(`at < %s`, filter.To)
	}

	// The count is of everything asked for, not of one page.
	var page store.DenialPage

	countErr := database.pool.QueryRow(ctx, `SELECT coalesce(sum(more), 0) FROM refused_requests `+where.sql(), where.arguments...).Scan(&page.More)
	if countErr != nil {
		return store.DenialPage{}, humane.Wrap(countErr, "The refused requests could not be counted.", advice)
	}

	if after != nil {
		if _, parseErr := time.Parse(time.RFC3339Nano, after[0]); parseErr != nil || !id.Valid(after[1]) {
			return store.DenialPage{}, invalidPage()
		}

		where.add(`(at, request_id) < (%s::text::timestamptz, %s::text::uuid)`, after[0], after[1])
	}

	rows, queryErr := database.pool.Query(ctx, `
		SELECT record, more, coalesce((SELECT name FROM users WHERE users.id = user_id), '')
		FROM refused_requests `+where.sql()+fmt.Sprintf(` ORDER BY at DESC, request_id DESC LIMIT %d`, pageSize+1), where.arguments...)
	if queryErr != nil {
		return store.DenialPage{}, humane.Wrap(queryErr, "The refused requests could not be read.", advice)
	}

	found, collectErr := pgx.CollectRows(rows, func(row pgx.CollectableRow) (store.ListedDenial, error) {
		var (
			listed store.ListedDenial
			record []byte
		)

		if scanErr := row.Scan(&record, &listed.More, &listed.UserName); scanErr != nil {
			return listed, scanErr
		}

		more := listed.More
		decodeErr := json.Unmarshal(record, &listed.Denial)
		listed.More = more

		return listed, decodeErr
	})
	if collectErr != nil {
		return store.DenialPage{}, humane.Wrap(collectErr, "The refused requests could not be read.", advice)
	}

	page.Items = found

	if len(found) > pageSize {
		last := found[pageSize-1]
		page.Items, page.NextPage = found[:pageSize], encodePage(last.At.UTC().Format(time.RFC3339Nano), storedID(last.RequestID, last.At))
	}

	return page, nil
}
