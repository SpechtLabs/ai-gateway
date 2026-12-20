package postgres

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
)

// totals is a sum over requests.
type totals struct {
	requests, errors int64
	upstreamErrors   int64
	failovers        int64
	usage            v1alpha1.Usage
	costMicros       int64
	durationMillis   int64
	firstByteMillis  int64
}

// upstreamError is how the gateway starts the error of a request that the
// provider failed, such as `upstream_529` or `upstream_stream_broke_off`.
const upstreamError = "upstream_"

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

	if event.Status >= 400 && strings.HasPrefix(event.Error, upstreamError) {
		sum.upstreamErrors += sign
	}

	if event.Attempts > 1 {
		sum.failovers += sign
	}
}

func (sum *totals) arguments(into pgx.NamedArgs) pgx.NamedArgs {
	maps.Copy(into, pgx.NamedArgs{
		"requests": sum.requests, "errors": sum.errors, "upstream_errors": sum.upstreamErrors, "failovers": sum.failovers,
		"cost_micros": sum.costMicros, "input_tokens": sum.usage.Input, "output_tokens": sum.usage.Output,
		"cache_read_tokens": sum.usage.CacheRead, "cache_write_tokens": sum.usage.CacheWrite,
		"cache_write_1h_tokens": sum.usage.CacheWrite1h,
		"duration_ms":           sum.durationMillis, "first_byte_ms": sum.firstByteMillis,
	})

	return into
}

// saveTotals adds what really changed to the totals and the sessions.
func saveTotals(ctx context.Context, transaction pgx.Tx, changes []change) error {
	for _, kept := range rollups() {
		if rollupErr := saveRollup(ctx, transaction, kept, changes); rollupErr != nil {
			return rollupErr
		}
	}

	if healthErr := saveHealth(ctx, transaction, changes); healthErr != nil {
		return healthErr
	}

	return saveSessions(ctx, transaction, changes)
}

// rollup is a table of totals.
type rollup struct {
	table string

	// time is the column with the start of the hour or the day.
	time string

	// span is the time one row covers.
	span time.Duration

	// personal is set for the totals that keep people apart. Their rows
	// have a hash of all dimensions as their key.
	personal bool
}

// rollups lists the tables of totals, from fine to coarse. summary.go picks
// the one that answers a question.
func rollups() []rollup {
	return []rollup{rollupHourly, rollupDaily, rollupModels}
}

var (
	rollupHourly = rollup{table: "usage_hourly", time: "hour", span: time.Hour, personal: true}
	rollupDaily  = rollup{table: "usage_daily", time: "day", span: 24 * time.Hour, personal: true}
	rollupModels = rollup{table: "usage_hourly_models", time: "hour", span: time.Hour}
)

// The counters every table of totals has.
const (
	totalColumns = `requests, errors, upstream_errors, failovers, input_tokens, output_tokens, cache_read_tokens,
		cache_write_tokens, cache_write_1h_tokens, cost_micros, duration_ms, first_byte_ms`

	totalValues = `@requests, @errors, @upstream_errors, @failovers, @input_tokens, @output_tokens, @cache_read_tokens,
		@cache_write_tokens, @cache_write_1h_tokens, @cost_micros, @duration_ms, @first_byte_ms`

	addTotals = `
		requests              = kept.requests + excluded.requests,
		errors                = kept.errors + excluded.errors,
		upstream_errors       = kept.upstream_errors + excluded.upstream_errors,
		failovers             = kept.failovers + excluded.failovers,
		input_tokens          = kept.input_tokens + excluded.input_tokens,
		output_tokens         = kept.output_tokens + excluded.output_tokens,
		cache_read_tokens     = kept.cache_read_tokens + excluded.cache_read_tokens,
		cache_write_tokens    = kept.cache_write_tokens + excluded.cache_write_tokens,
		cache_write_1h_tokens = kept.cache_write_1h_tokens + excluded.cache_write_1h_tokens,
		cost_micros           = kept.cost_micros + excluded.cost_micros,
		duration_ms           = kept.duration_ms + excluded.duration_ms,
		first_byte_ms         = kept.first_byte_ms + excluded.first_byte_ms`
)

// statement returns the insert that adds to a row, or creates it.
func (kept rollup) statement() string {
	if !kept.personal {
		return fmt.Sprintf(`
			INSERT INTO %[1]s AS kept (%[2]s, client, model, upstream, %[3]s)
			VALUES (@at, @client, @model, @upstream, %[4]s)
			ON CONFLICT (%[2]s, client, model, upstream) DO UPDATE SET %[5]s`,
			kept.table, kept.time, totalColumns, totalValues, addTotals)
	}

	return fmt.Sprintf(`
		INSERT INTO %[1]s AS kept (%[2]s, key, user_id, groups, client, model, upstream, %[3]s)
		VALUES (@at, @key, @user_id, @groups, @client, @model, @upstream, %[4]s)
		ON CONFLICT (%[2]s, key) DO UPDATE SET %[5]s`,
		kept.table, kept.time, totalColumns, totalValues, addTotals)
}

// cell identifies a row of a table of totals.
type cell struct {
	unix int64
	key  string
}

func (kept rollup) cell(event row) (cell, error) {
	at := event.StartedAt.Truncate(kept.span).Unix()

	if !kept.personal {
		return cell{unix: at, key: event.Client + "\x00" + event.Model + "\x00" + event.Upstream}, nil
	}

	encoded, encodeErr := json.Marshal([]any{event.User, event.Groups, event.Client, event.Model, event.Upstream})

	return cell{unix: at, key: hashID(sha256.Sum256(encoded))}, encodeErr
}

func saveRollup(ctx context.Context, transaction pgx.Tx, kept rollup, changes []change) error {
	type bucket struct {
		example row
		totals
	}

	buckets := map[cell]*bucket{}

	count := func(event row, sign int64) error {
		key, keyErr := kept.cell(event)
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

	// Sorted, so that two workers take the rows in the same order.
	keys := slices.SortedFunc(maps.Keys(buckets), func(left, right cell) int {
		return cmp.Or(cmp.Compare(left.unix, right.unix), cmp.Compare(left.key, right.key))
	})

	statement, batch := kept.statement(), &pgx.Batch{}

	for _, key := range keys {
		changed := buckets[key]
		if changed.totals == (totals{}) {
			continue
		}

		batch.Queue(statement, changed.arguments(pgx.NamedArgs{
			"at": time.Unix(key.unix, 0), "key": key.key, userColumn: changed.example.User, "groups": changed.example.Groups,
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
