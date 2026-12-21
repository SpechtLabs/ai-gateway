package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// expireBatch is how many rows of ended content one statement deletes, so
// that no statement holds its locks for long.
const expireBatch = 500

// SaveContent implements store.Worker. Storing the same content twice
// changes nothing but its end.
func (database *Database) SaveContent(ctx context.Context, contents []state.Content, now, until time.Time) humane.Error {
	batch := &pgx.Batch{}

	for _, content := range contents {
		encoded, encodeErr := json.Marshal(content)
		if encodeErr != nil {
			return humane.Wrap(encodeErr, "The content of a request could not be written.", "Report this as a bug.")
		}

		// Postgres keeps no zero byte in a text.
		text := strings.ReplaceAll(string(encoded), `\u0000`, "")

		batch.Queue(`
			INSERT INTO request_content (request_id, user_id, started_at, stored_at, expires_at, content)
			VALUES ($1, $2, $3, $4, $5, $6)
			ON CONFLICT (request_id) DO UPDATE SET content = excluded.content, stored_at = excluded.stored_at, expires_at = excluded.expires_at`,
			storedID(content.RequestID, content.StartedAt), cleanText(content.User), content.StartedAt, now, until, text)
	}

	if saveErr := database.pool.SendBatch(ctx, batch).Close(); saveErr != nil {
		return humane.Wrap(saveErr, "The content of requests could not be stored.", advice)
	}

	return nil
}

// ExpireContent implements store.Worker.
func (database *Database) ExpireContent(ctx context.Context, now time.Time) humane.Error {
	for ctx.Err() == nil {
		deleted, deleteErr := database.pool.Exec(ctx, `
			DELETE FROM request_content WHERE request_id IN (
				SELECT request_id FROM request_content WHERE expires_at <= $1 ORDER BY expires_at LIMIT $2)`, now, expireBatch)
		if deleteErr != nil {
			return humane.Wrap(deleteErr, "Content that has ended could not be deleted.", advice)
		}

		if deleted.RowsAffected() < expireBatch {
			return nil
		}
	}

	return nil
}

// StoredContent implements store.Reader.
func (database *Database) StoredContent(ctx context.Context, requestIDs []string, now time.Time) (map[string]bool, humane.Error) {
	stored := map[string]bool{}

	valid := make([]string, 0, len(requestIDs))
	for _, id := range requestIDs {
		if parsed, parseErr := uuid.Parse(id); parseErr == nil {
			valid = append(valid, parsed.String())
		}
	}

	if len(valid) == 0 {
		return stored, nil
	}

	rows, queryErr := database.pool.Query(ctx, `SELECT request_id::text FROM request_content WHERE request_id = ANY($1::uuid[]) AND expires_at > $2`, valid, now)
	if queryErr != nil {
		return nil, humane.Wrap(queryErr, "The stored content could not be looked up.", advice)
	}

	var id string

	if _, scanErr := pgx.ForEachRow(rows, []any{&id}, func() error {
		stored[id] = true

		return nil
	}); scanErr != nil {
		return nil, humane.Wrap(scanErr, "The stored content could not be looked up.", advice)
	}

	return stored, nil
}

// ReadContent implements store.Writer. The entry of the audit log is written
// with the read, or the content isn't returned.
func (database *Database) ReadContent(ctx context.Context, requestID string, now time.Time, entry v1alpha1.AuditEntry) (state.Content, humane.Error) {
	missing := notFound("Nothing is stored for this request.", "Content is kept for `store.keepContent` only, and not for requests under a rule of zero data retention.")

	parsed, parseErr := uuid.Parse(requestID)
	if parseErr != nil {
		return state.Content{}, missing
	}

	var text string

	readErr := pgx.BeginTxFunc(ctx, database.pool, pgx.TxOptions{}, func(transaction pgx.Tx) error {
		scanErr := transaction.QueryRow(ctx, `SELECT content FROM request_content WHERE request_id = $1 AND expires_at > $2`, parsed.String(), now).Scan(&text)
		if scanErr != nil {
			return scanErr
		}

		return audit(ctx, transaction, entry)
	})
	if errors.Is(readErr, pgx.ErrNoRows) {
		return state.Content{}, missing
	}

	if readErr != nil {
		return state.Content{}, humane.Wrap(readErr, "The content of the request could not be read.", advice)
	}

	var content state.Content
	if decodeErr := json.Unmarshal([]byte(text), &content); decodeErr != nil {
		return state.Content{}, humane.Wrap(decodeErr, "The stored content of the request is damaged.", advice)
	}

	return content, nil
}
