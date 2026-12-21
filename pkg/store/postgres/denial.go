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

	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// SaveDenials implements store.Worker. Storing the same one twice changes
// nothing.
func (database *Database) SaveDenials(ctx context.Context, denials []state.Denial) humane.Error {
	batch := &pgx.Batch{}

	for _, denial := range denials {
		encoded, encodeErr := json.Marshal(denial)
		if encodeErr != nil {
			return humane.Wrap(encodeErr, "A refusal could not be written.", "Report this as a bug.")
		}

		// The name of the model is the client's own text, and jsonb keeps
		// no zero byte.
		batch.Queue(`INSERT INTO refused_requests (request_id, at, user_id, record) VALUES ($1, $2, $3, $4) ON CONFLICT (request_id) DO NOTHING`,
			storedID(denial.RequestID, denial.At), denial.At, cleanText(denial.User), strings.ReplaceAll(string(encoded), `\u0000`, ""))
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

	var record []byte

	scanErr := database.pool.QueryRow(ctx, `SELECT record FROM refused_requests WHERE request_id = $1`, parsed.String()).Scan(&record)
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

	return denial, nil
}
