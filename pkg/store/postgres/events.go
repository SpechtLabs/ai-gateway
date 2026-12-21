package postgres

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5"
	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/store"
)

const selectEvent = `
	SELECT cursor, request_id::text, started_at, user_id, user_name, groups, client, client_version,
	       session, agent, endpoint, requested_model, model, upstream, retention, status, error,
	       first_byte_ms, duration_ms, attempts, input_tokens, output_tokens, cache_read_tokens,
	       cache_write_tokens, cache_write_1h_tokens, cost_micros, kind, findings, side, tried, tags, agent_name, agent_parent,
	       coalesce((decision->>'zeroRetention')::boolean, false)
	FROM usage_events `

func scanEvent(found pgx.CollectableRow) (v1alpha1.UsageEvent, error) {
	var (
		event    v1alpha1.UsageEvent
		findings []byte
		tried    []byte
		unstored bool
	)

	scanErr := found.Scan(&event.Cursor, &event.RequestID, &event.StartedAt, &event.User, &event.UserName, &event.Groups, &event.Client, &event.ClientVersion,
		&event.Session, &event.Agent, &event.Endpoint, &event.RequestedModel, &event.Model, &event.Upstream, &event.Retention, &event.Status, &event.Error,
		&event.FirstByteMillis, &event.DurationMillis, &event.Attempts, &event.Usage.Input, &event.Usage.Output, &event.Usage.CacheRead,
		&event.Usage.CacheWrite, &event.Usage.CacheWrite1h, &event.CostMicros, &event.Kind, &findings, &event.Side, &tried, &event.Tags, &event.AgentName, &event.AgentParent, &unstored)
	if scanErr != nil {
		return event, scanErr
	}

	// The admin API keeps this only where the gateway stores content.
	if unstored {
		event.ContentNotKept = v1alpha1.NotKeptPolicy
	}

	if decodeErr := json.Unmarshal(tried, &event.Tried); decodeErr != nil {
		return event, decodeErr
	}

	decodeErr := json.Unmarshal(findings, &event.Findings)

	return event, decodeErr
}

// Events implements store.Reader.
func (database *Database) Events(ctx context.Context, filter store.EventFilter) ([]v1alpha1.UsageEvent, humane.Error) {
	where, filterErr := eventConditions(filter.Scope)
	if filterErr != nil {
		return nil, filterErr
	}

	order := "ASC"

	if filter.Descending {
		order = "DESC"

		if filter.Cursor > 0 {
			where.add("cursor < %s", filter.Cursor)
		}
	} else {
		where.add("cursor > %s", filter.Cursor)
	}

	rows, queryErr := database.pool.Query(ctx, selectEvent+where.sql()+fmt.Sprintf(` ORDER BY cursor %s LIMIT %d`, order, filter.Limit), where.arguments...)
	if queryErr != nil {
		return nil, humane.Wrap(queryErr, "The usage events could not be read.", advice)
	}

	events, collectErr := pgx.CollectRows(rows, scanEvent)
	if collectErr != nil {
		return nil, humane.Wrap(collectErr, "The usage events could not be read.", advice)
	}

	return events, nil
}
