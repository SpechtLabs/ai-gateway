package postgres

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"maps"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
)

// totals is a sum over requests.
type totals struct {
	requests, errors int64
	usage            v1alpha1.Usage
	costMicros       int64
	durationMillis   int64
	firstByteMillis  int64
}

// add counts a request, or takes it away again with the sign -1.
func (sum *totals) add(event row, sign int64) {
	sum.requests += sign
	sum.costMicros += sign * int64(event.Cost)
	sum.durationMillis += sign * event.DurationMillis
	sum.firstByteMillis += sign * event.FirstByteMillis
	sum.usage.Input += sign * event.Usage.Input
	sum.usage.Output += sign * event.Usage.Output
	sum.usage.CacheRead += sign * event.Usage.CacheRead
	sum.usage.CacheWrite += sign * event.Usage.CacheWrite
	sum.usage.CacheWrite1h += sign * event.Usage.CacheWrite1h

	if event.Status >= 400 {
		sum.errors += sign
	}
}

func (sum *totals) arguments(into pgx.NamedArgs) pgx.NamedArgs {
	maps.Copy(into, pgx.NamedArgs{
		"requests": sum.requests, "errors": sum.errors, "cost_micros": sum.costMicros,
		"input_tokens": sum.usage.Input, "output_tokens": sum.usage.Output,
		"cache_read_tokens": sum.usage.CacheRead, "cache_write_tokens": sum.usage.CacheWrite,
		"cache_write_1h_tokens": sum.usage.CacheWrite1h,
		"duration_ms":           sum.durationMillis, "first_byte_ms": sum.firstByteMillis,
	})

	return into
}

// saveTotals adds what really changed to the hourly totals and the sessions.
func saveTotals(ctx context.Context, transaction pgx.Tx, changes []change) error {
	if hourErr := saveHours(ctx, transaction, changes); hourErr != nil {
		return hourErr
	}

	return saveSessions(ctx, transaction, changes)
}

// hour identifies a row of the hourly totals.
type hour struct {
	unix int64
	hash [sha256.Size]byte
}

func hourOf(event row) (hour, error) {
	encoded, encodeErr := json.Marshal([]any{event.User, event.Groups, event.Client, event.Model, event.Upstream})

	return hour{unix: event.StartedAt.Truncate(time.Hour).Unix(), hash: sha256.Sum256(encoded)}, encodeErr
}

func saveHours(ctx context.Context, transaction pgx.Tx, changes []change) error {
	type bucket struct {
		example row
		totals
	}

	buckets := map[hour]*bucket{}

	count := func(event row, sign int64) error {
		key, keyErr := hourOf(event)
		if keyErr != nil {
			return keyErr
		}

		if buckets[key] == nil {
			buckets[key] = &bucket{example: event}
		}

		buckets[key].add(event, sign)

		return nil
	}

	for _, changed := range changes {
		// A correction can move a request to another upstream.
		if changed.corrected {
			if countErr := count(changed.old, -1); countErr != nil {
				return countErr
			}
		}

		if countErr := count(changed.current, 1); countErr != nil {
			return countErr
		}
	}

	keys := slices.SortedFunc(maps.Keys(buckets), func(left, right hour) int {
		return cmp.Or(cmp.Compare(left.unix, right.unix), slices.Compare(left.hash[:], right.hash[:]))
	})

	batch := &pgx.Batch{}

	for _, key := range keys {
		changed := buckets[key]
		if changed.totals == (totals{}) {
			continue
		}

		batch.Queue(`
			INSERT INTO usage_hourly (
				hour, key, user_id, groups, client, model, upstream, requests, errors, input_tokens, output_tokens,
				cache_read_tokens, cache_write_tokens, cache_write_1h_tokens, cost_micros, duration_ms, first_byte_ms)
			VALUES (
				@hour, @key, @user_id, @groups, @client, @model, @upstream, @requests, @errors, @input_tokens, @output_tokens,
				@cache_read_tokens, @cache_write_tokens, @cache_write_1h_tokens, @cost_micros, @duration_ms, @first_byte_ms)
			ON CONFLICT (hour, key) DO UPDATE SET
				requests              = usage_hourly.requests + excluded.requests,
				errors                = usage_hourly.errors + excluded.errors,
				input_tokens          = usage_hourly.input_tokens + excluded.input_tokens,
				output_tokens         = usage_hourly.output_tokens + excluded.output_tokens,
				cache_read_tokens     = usage_hourly.cache_read_tokens + excluded.cache_read_tokens,
				cache_write_tokens    = usage_hourly.cache_write_tokens + excluded.cache_write_tokens,
				cache_write_1h_tokens = usage_hourly.cache_write_1h_tokens + excluded.cache_write_1h_tokens,
				cost_micros           = usage_hourly.cost_micros + excluded.cost_micros,
				duration_ms           = usage_hourly.duration_ms + excluded.duration_ms,
				first_byte_ms         = usage_hourly.first_byte_ms + excluded.first_byte_ms`,
			changed.arguments(pgx.NamedArgs{
				"hour": time.Unix(key.unix, 0), "key": key.hash[:], userColumn: changed.example.User, "groups": changed.example.Groups,
				clientColumn: changed.example.Client, "model": changed.example.Model, "upstream": changed.example.Upstream,
			}))
	}

	return transaction.SendBatch(ctx, batch).Close()
}

// conversation identifies a session. Clients choose the IDs, so the user
// belongs to it.
type conversation struct{ user, identifier string }

// session is what requests add to a session.
type session struct {
	totals
	started, ended time.Time
	name, client   string
	models         []string
}

// add counts a request. A correction keeps the user and the session, so the
// old event belongs here too. A session keeps its first start and last end.
func (session *session) add(changed change) {
	event := changed.current
	ended := event.StartedAt.Add(time.Duration(event.DurationMillis) * time.Millisecond)

	session.totals.add(event, 1)

	if changed.corrected {
		session.totals.add(changed.old, -1)
	}

	if session.started.IsZero() || event.StartedAt.Before(session.started) {
		session.started = event.StartedAt
	}

	if ended.After(session.ended) {
		session.ended = ended
	}

	if event.Model != "" && !slices.Contains(session.models, event.Model) {
		session.models = append(session.models, event.Model)
	}

	session.name, session.client = cmp.Or(event.UserName, session.name), cmp.Or(event.Client, session.client)
}

func saveSessions(ctx context.Context, transaction pgx.Tx, changes []change) error {
	sessions := map[conversation]*session{}

	for _, changed := range changes {
		if changed.current.Session == "" {
			continue
		}

		key := conversation{user: changed.current.User, identifier: changed.current.Session}
		if sessions[key] == nil {
			sessions[key] = &session{models: []string{}}
		}

		sessions[key].add(changed)
	}

	keys := slices.SortedFunc(maps.Keys(sessions), func(left, right conversation) int {
		return cmp.Or(cmp.Compare(left.user, right.user), cmp.Compare(left.identifier, right.identifier))
	})

	batch := &pgx.Batch{}

	for _, key := range keys {
		changed := sessions[key]
		slices.Sort(changed.models)

		batch.Queue(`
			INSERT INTO sessions (
				user_id, id, user_name, client, models, started_at, ended_at, requests, errors, input_tokens, output_tokens,
				cache_read_tokens, cache_write_tokens, cache_write_1h_tokens, cost_micros)
			VALUES (
				@user_id, @id, @user_name, @client, @models, @started_at, @ended_at, @requests, @errors, @input_tokens, @output_tokens,
				@cache_read_tokens, @cache_write_tokens, @cache_write_1h_tokens, @cost_micros)
			ON CONFLICT (user_id, id) DO UPDATE SET
				user_name             = coalesce(nullif(excluded.user_name, ''), sessions.user_name),
				client                = coalesce(nullif(excluded.client, ''), sessions.client),
				models                = ARRAY(SELECT DISTINCT unnest(sessions.models || excluded.models) ORDER BY 1),
				started_at            = least(sessions.started_at, excluded.started_at),
				ended_at              = greatest(sessions.ended_at, excluded.ended_at),
				requests              = sessions.requests + excluded.requests,
				errors                = sessions.errors + excluded.errors,
				input_tokens          = sessions.input_tokens + excluded.input_tokens,
				output_tokens         = sessions.output_tokens + excluded.output_tokens,
				cache_read_tokens     = sessions.cache_read_tokens + excluded.cache_read_tokens,
				cache_write_tokens    = sessions.cache_write_tokens + excluded.cache_write_tokens,
				cache_write_1h_tokens = sessions.cache_write_1h_tokens + excluded.cache_write_1h_tokens,
				cost_micros           = sessions.cost_micros + excluded.cost_micros`,
			changed.arguments(pgx.NamedArgs{
				userColumn: key.user, "id": key.identifier, "user_name": changed.name, clientColumn: changed.client,
				"models": changed.models, "started_at": changed.started, "ended_at": changed.ended,
			}))
	}

	return transaction.SendBatch(ctx, batch).Close()
}
