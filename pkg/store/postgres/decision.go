package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/store"
)

// aroundID is how far the start of a request can be from the time in its
// ID. The gateway makes the ID when the request arrives, so this is far more
// than it needs, and it keeps the search to the partitions of two days.
const aroundID = 24 * time.Hour

// Decision implements store.Reader.
func (database *Database) Decision(ctx context.Context, requestID string) (store.Decision, humane.Error) {
	missing := notFound("There is no such request.", "Check the request ID. Requests older than `store.keepEvents` are gone.")

	parsed, parseErr := uuid.Parse(requestID)
	if parseErr != nil {
		return store.Decision{}, missing
	}

	const query = `SELECT user_id, requested_model, model, tried, decision, attempts, upstream, model_id, status, first_byte_ms, duration_ms, upstream_request_id
		FROM usage_events WHERE request_id = $1`

	var (
		found           store.Decision
		tried, decision []byte
	)

	last := &found.Last
	into := []any{&found.User, &found.RequestedModel, &found.Model, &tried, &decision, &found.Calls,
		&last.Upstream, &last.ModelID, &last.Status, &last.FirstByteMillis, &last.DurationMillis, &last.RequestID}

	scanErr := pgx.ErrNoRows

	// An ID of version 7 says when it was made, and with it which
	// partitions can hold the request. The gateway makes such an ID when the
	// request arrives. An ID from elsewhere can carry any time, so a miss is
	// looked for everywhere.
	if parsed.Version() == 7 { //nolint:mnd // The version of time-ordered UUIDs.
		made := time.Unix(parsed.Time().UnixTime())

		scanErr = database.pool.QueryRow(ctx, query+` AND started_at >= $2 AND started_at < $3 ORDER BY started_at DESC LIMIT 1`,
			parsed.String(), made.Add(-aroundID), made.Add(aroundID)).Scan(into...)
	}

	if errors.Is(scanErr, pgx.ErrNoRows) {
		scanErr = database.pool.QueryRow(ctx, query+` ORDER BY started_at DESC LIMIT 1`, parsed.String()).
			Scan(into...)
	}

	if errors.Is(scanErr, pgx.ErrNoRows) {
		return store.Decision{}, missing
	}

	if scanErr != nil {
		return store.Decision{}, humane.Wrap(scanErr, "The request could not be read.", advice)
	}

	if decodeErr := json.Unmarshal(tried, &found.Tried); decodeErr != nil {
		return store.Decision{}, humane.Wrap(decodeErr, "The calls of the request are damaged.", advice)
	}

	if len(decision) > 0 {
		if decodeErr := json.Unmarshal(decision, &found.Trace); decodeErr != nil {
			return store.Decision{}, humane.Wrap(decodeErr, "The trace of the request is damaged.", advice)
		}
	}

	return found, nil
}
