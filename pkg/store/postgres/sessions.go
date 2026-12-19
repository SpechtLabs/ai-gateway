package postgres

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/store"
	"github.com/spechtlabs/ai-gateway/pkg/store/query"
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

// sessionConditions compares the totals of a session, and looks for one
// request that satisfies all filters about requests.
func sessionConditions(scope store.Scope) *conditions {
	where := &conditions{}

	if scope.User != "" {
		where.add("session.user_id = %s", scope.User)
	}

	where.addRange("session.started_at", scope)

	// The parameters are numbered over both, so they share the list.
	requests := &conditions{}

	for _, term := range scope.Query {
		requests.arguments = where.arguments
		isRequest := requests.addRequest(term)
		where.arguments = requests.arguments

		if isRequest {
			continue
		}

		switch term.Field {
		case query.FieldText:
			where.addAny("strpos(lower(session.id), lower(%s)) > 0 OR "+strings.Replace(ofSession, "AND %s)", "AND "+requestContains+")", 1), term.Any)
		case query.FieldSession:
			where.addAny("strpos(lower(session.id), lower(%s)) > 0", term.Any)
		case query.FieldUser:
			where.addAny("strpos(lower(session.user_id), lower(%s)) > 0 OR strpos(lower(session.user_name), lower(%s)) > 0", term.Any)
		case query.FieldCost:
			where.add(compare("session.cost_micros", term.Operator), term.Number)
		case query.FieldDuration:
			where.add(compare("extract(epoch FROM session.ended_at - session.started_at) * 1000", term.Operator), term.Number)
		case query.FieldAfter:
			where.add("session.started_at >= %s", term.Time)
		case query.FieldBefore:
			where.add("session.started_at < %s", term.Time)
		}
	}

	if len(requests.parts) > 0 {
		where.parts = append(where.parts, fmt.Sprintf(ofSession, strings.Join(requests.parts, " AND ")))
	}

	return where
}

// Sessions implements store.Reader.
func (database *Database) Sessions(ctx context.Context, filter store.SessionFilter) (v1alpha1.SessionList, humane.Error) {
	after, pageErr := decodePage(filter.Page, 3)
	if pageErr != nil {
		return v1alpha1.SessionList{}, pageErr
	}

	where, sorted, kind := sessionConditions(filter.Scope), "session.started_at", "timestamptz"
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

	list := v1alpha1.SessionList{Items: sessions}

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
