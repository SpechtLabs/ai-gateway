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

	exact := []struct{ column, value string }{{"user_id", filter.User}, {"server", filter.Server}, {"tool", filter.Tool}, {"decision", filter.Decision}}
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
