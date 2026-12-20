package postgres

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/store"
)

// maxSessionEvents bounds the requests of one session.
const maxSessionEvents = 10_000

const selectSession = `
	SELECT session.id, session.user_id, session.user_name, session.client, session.models, session.started_at,
	       session.ended_at, session.requests, session.errors, session.input_tokens, session.output_tokens,
	       session.cache_read_tokens, session.cache_write_tokens, session.cache_write_1h_tokens, session.cost_micros
	FROM sessions AS session `

// ofSession finds the requests of the session in the outer query. The time
// keeps Postgres from looking into every partition.
const ofSession = `EXISTS (
	SELECT 1 FROM usage_events AS event
	WHERE event.session = session.id AND event.user_id = session.user_id
	  AND event.started_at BETWEEN session.started_at AND session.ended_at AND %s)`

func scanSession(found pgx.CollectableRow) (v1alpha1.Session, error) {
	var session v1alpha1.Session

	scanErr := found.Scan(&session.ID, &session.User, &session.UserName, &session.Client, &session.Models, &session.StartedAt,
		&session.EndedAt, &session.Requests, &session.Errors, &session.Usage.Input, &session.Usage.Output,
		&session.Usage.CacheRead, &session.Usage.CacheWrite, &session.Usage.CacheWrite1h, &session.CostMicros)

	return session, scanErr
}

// Sessions implements store.Reader.
func (database *Database) Sessions(ctx context.Context, filter store.SessionFilter) (v1alpha1.SessionList, humane.Error) {
	after, pageErr := decodePage(filter.Page, 3)
	if pageErr != nil {
		return v1alpha1.SessionList{}, pageErr
	}

	where, filterErr := sessionConditions(filter.Scope)
	if filterErr != nil {
		return v1alpha1.SessionList{}, filterErr
	}

	// Before the page narrows the question.
	var total *v1alpha1.SessionTotal

	if after == nil {
		total = &v1alpha1.SessionTotal{}

		totalErr := database.pool.QueryRow(ctx, `
			SELECT count(*), coalesce(sum(session.requests), 0)::bigint, coalesce(sum(session.errors), 0)::bigint,
			       coalesce(sum(session.cost_micros), 0)::bigint
			FROM sessions AS session `+where.sql(), where.arguments...).Scan(&total.Sessions, &total.Requests, &total.Errors, &total.CostMicros)
		if totalErr != nil {
			return v1alpha1.SessionList{}, humane.Wrap(totalErr, "The sessions could not be added up.", advice)
		}
	}

	sorted, kind := "session.started_at", "timestamptz"
	if filter.ByCost {
		sorted, kind = "session.cost_micros", "bigint"
	}

	if after != nil {
		if !validPosition(after[0], filter.ByCost) {
			return v1alpha1.SessionList{}, invalidPage()
		}

		where.add("("+sorted+", session.user_id, session.id) < (%s::text::"+kind+", %s, %s)", after[0], after[1], after[2])
	}

	statement := selectSession + where.sql() + fmt.Sprintf(" ORDER BY %s DESC, session.user_id DESC, session.id DESC LIMIT %d", sorted, pageSize+1)

	rows, queryErr := database.pool.Query(ctx, statement, where.arguments...)
	if queryErr != nil {
		return v1alpha1.SessionList{}, humane.Wrap(queryErr, "The sessions could not be read.", advice)
	}

	sessions, collectErr := pgx.CollectRows(rows, scanSession)
	if collectErr != nil {
		return v1alpha1.SessionList{}, humane.Wrap(collectErr, "The sessions could not be read.", advice)
	}

	list := v1alpha1.SessionList{Items: sessions, Total: total}

	if len(sessions) > pageSize {
		last := sessions[pageSize-1]
		list.Items = sessions[:pageSize]

		position := last.StartedAt.UTC().Format(time.RFC3339Nano)
		if filter.ByCost {
			position = strconv.FormatInt(last.CostMicros, 10)
		}

		list.NextPage = encodePage(position, last.User, last.ID)
	}

	return list, nil
}

// validPosition checks the sorted column in a page token.
func validPosition(text string, byCost bool) bool {
	if byCost {
		_, parseErr := strconv.ParseInt(text, 10, 64)

		return parseErr == nil
	}

	_, parseErr := time.Parse(time.RFC3339Nano, text)

	return parseErr == nil
}

// Session implements store.Reader.
func (database *Database) Session(ctx context.Context, user, identifier string) (v1alpha1.SessionDetail, humane.Error) {
	rows, queryErr := database.pool.Query(ctx, selectSession+`
		WHERE session.id = $1 AND ($2 = '' OR session.user_id = $2)
		ORDER BY session.started_at DESC LIMIT 1`, identifier, user)
	if queryErr != nil {
		return v1alpha1.SessionDetail{}, humane.Wrap(queryErr, "The session could not be read.", advice)
	}

	session, readErr := pgx.CollectExactlyOneRow(rows, scanSession)
	if errors.Is(readErr, pgx.ErrNoRows) {
		return v1alpha1.SessionDetail{}, notFound("There is no such session.",
			"Check the link. Sessions of other people are only visible to viewers and admins.")
	}

	if readErr != nil {
		return v1alpha1.SessionDetail{}, humane.Wrap(readErr, "The session could not be read.", advice)
	}

	rows, queryErr = database.pool.Query(ctx, selectEvent+fmt.Sprintf(`
		WHERE session = $1 AND user_id = $2 AND started_at BETWEEN $3 AND $4
		ORDER BY started_at, request_id LIMIT %d`, maxSessionEvents), session.ID, session.User, session.StartedAt, session.EndedAt)
	if queryErr != nil {
		return v1alpha1.SessionDetail{}, humane.Wrap(queryErr, "The requests of the session could not be read.", advice)
	}

	events, collectErr := pgx.CollectRows(rows, scanEvent)
	if collectErr != nil {
		return v1alpha1.SessionDetail{}, humane.Wrap(collectErr, "The requests of the session could not be read.", advice)
	}

	return v1alpha1.SessionDetail{Session: session, Events: events}, nil
}
