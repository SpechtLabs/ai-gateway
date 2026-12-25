package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/id"
	"github.com/spechtlabs/ai-gateway/pkg/state"
	"github.com/spechtlabs/ai-gateway/pkg/store"
)

// SaveCalls implements store.Worker. A call that is stored already stays
// as it is, so two workers may store the same ones.
func (database *Database) SaveCalls(ctx context.Context, calls []state.ToolCall) humane.Error {
	batch := &pgx.Batch{}

	for _, call := range calls {
		encoded, encodeErr := json.Marshal(call)
		if encodeErr != nil {
			return humane.Wrap(encodeErr, "The record of a tool call could not be written.", "Report this as a bug.")
		}

		// The name of the tool is the client's own text, and jsonb keeps
		// no zero byte.
		batch.Queue(`
			INSERT INTO mcp_calls (id, at, user_id, server, tool, decision, record) VALUES ($1, $2, $3, $4, $5, $6, $7)
			ON CONFLICT (id) DO NOTHING`,
			storedID(call.ID, call.At), call.At, cleanText(call.User), cleanText(call.Server), cleanText(call.Tool), cleanText(call.Decision),
			strings.ReplaceAll(string(encoded), `\u0000`, ""))
	}

	if saveErr := database.pool.SendBatch(ctx, batch).Close(); saveErr != nil {
		return humane.Wrap(saveErr, "The records of tool calls could not be stored.", advice)
	}

	return nil
}

// ExpireCalls implements store.Worker.
func (database *Database) ExpireCalls(ctx context.Context, before time.Time) humane.Error {
	for ctx.Err() == nil {
		deleted, deleteErr := database.pool.Exec(ctx, `
			DELETE FROM mcp_calls WHERE id IN (SELECT id FROM mcp_calls WHERE at < $1 ORDER BY at LIMIT $2)`, before, expireBatch)
		if deleteErr != nil {
			return humane.Wrap(deleteErr, "Old records of tool calls could not be deleted.", advice)
		}

		if deleted.RowsAffected() < expireBatch {
			break
		}
	}

	return nil
}

// Calls implements store.Reader.
func (database *Database) Calls(ctx context.Context, filter store.CallFilter) (store.CallPage, humane.Error) {
	after, pageErr := decodePage(filter.Page, 2) //nolint:mnd // A time and an ID.
	if pageErr != nil {
		return store.CallPage{}, pageErr
	}

	where := &conditions{}

	// The first half of the last one is what the index of calls with a
	// session is for.
	exact := []struct{ column, value string }{
		{"user_id", filter.User}, {"server", filter.Server}, {"tool", filter.Tool}, {"decision", filter.Decision},
		{`record->>'session' <> '' AND record->>'session'`, filter.Session},
	}
	for _, wanted := range exact {
		if wanted.value != "" {
			where.add(wanted.column+` = %s`, wanted.value)
		}
	}

	if !filter.From.IsZero() {
		where.add(`at >= %s`, filter.From)
	}

	if !filter.To.IsZero() {
		where.add(`at < %s`, filter.To)
	}

	if after != nil {
		if _, parseErr := time.Parse(time.RFC3339Nano, after[0]); parseErr != nil || !id.Valid(after[1]) {
			return store.CallPage{}, invalidPage()
		}

		where.add(`(at, id) < (%s::text::timestamptz, %s::text::uuid)`, after[0], after[1])
	}

	rows, queryErr := database.pool.Query(ctx, `
		SELECT record, coalesce((SELECT name FROM users WHERE users.id = user_id), '')
		FROM mcp_calls `+where.sql()+fmt.Sprintf(` ORDER BY at DESC, id DESC LIMIT %d`, pageSize+1), where.arguments...)
	if queryErr != nil {
		return store.CallPage{}, humane.Wrap(queryErr, "The tool calls could not be read.", advice)
	}

	found, collectErr := pgx.CollectRows(rows, func(row pgx.CollectableRow) (store.ListedCall, error) {
		var (
			listed store.ListedCall
			record []byte
		)

		if scanErr := row.Scan(&record, &listed.UserName); scanErr != nil {
			return listed, scanErr
		}

		return listed, json.Unmarshal(record, &listed.ToolCall)
	})
	if collectErr != nil {
		return store.CallPage{}, humane.Wrap(collectErr, "The tool calls could not be read.", advice)
	}

	page := store.CallPage{Items: found}

	if len(found) > pageSize {
		last := found[pageSize-1]
		page.Items, page.NextPage = found[:pageSize], encodePage(last.At.UTC().Format(time.RFC3339Nano), storedID(last.ID, last.At))
	}

	return page, nil
}

// Connected implements store.Reader.
func (database *Database) Connected(ctx context.Context, server string) ([]store.Connected, humane.Error) {
	rows, queryErr := database.pool.Query(ctx, `
		SELECT user_id, coalesce((SELECT name FROM users WHERE users.id = user_id), ''), server, state, connected_at, updated_at
		FROM mcp_vault WHERE kind = $1 AND NOT deleted AND ($2 = '' OR server = $2)
		ORDER BY server, user_id LIMIT $3`, state.KindGrant, server, store.MaxConnected)
	if queryErr != nil {
		return nil, humane.Wrap(queryErr, "The sign-ins at MCP servers could not be read.", advice)
	}

	found, collectErr := pgx.CollectRows(rows, func(row pgx.CollectableRow) (store.Connected, error) {
		var (
			connected store.Connected
			standing  string
		)

		scanErr := row.Scan(&connected.User, &connected.UserName, &connected.Server, &standing, &connected.ConnectedAt, &connected.RenewedAt)
		connected.Lost = standing == state.GrantLost
		connected.ConnectedAt, connected.RenewedAt = connected.ConnectedAt.UTC(), connected.RenewedAt.UTC()

		return connected, scanErr
	})
	if collectErr != nil {
		return nil, humane.Wrap(collectErr, "The sign-ins at MCP servers could not be read.", advice)
	}

	return found, nil
}

// CallSessions implements store.Reader.
func (database *Database) CallSessions(ctx context.Context, since time.Time) ([]store.CallSession, humane.Error) {
	rows, queryErr := database.pool.Query(ctx, `
		SELECT record->>'session', user_id, coalesce((SELECT name FROM users WHERE users.id = user_id), ''), server,
			coalesce(max(record->>'client'), ''), min(at), max(at), count(*), count(*) FILTER (WHERE decision = $2)
		FROM mcp_calls WHERE at >= $1 AND record->>'session' <> ''
		GROUP BY record->>'session', user_id, server
		ORDER BY max(at) DESC, record->>'session' LIMIT $3`, since, state.CallDenied, store.MaxCallSessions)
	if queryErr != nil {
		return nil, humane.Wrap(queryErr, "The sessions of MCP clients could not be read.", advice)
	}

	found, collectErr := pgx.CollectRows(rows, func(row pgx.CollectableRow) (store.CallSession, error) {
		var session store.CallSession

		scanErr := row.Scan(&session.Session, &session.User, &session.UserName, &session.Server, &session.Client, &session.First, &session.Last, &session.Calls, &session.Denied)
		session.First, session.Last = session.First.UTC(), session.Last.UTC()

		return session, scanErr
	})
	if collectErr != nil {
		return nil, humane.Wrap(collectErr, "The sessions of MCP clients could not be read.", advice)
	}

	return found, nil
}
