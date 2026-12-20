package postgres

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/state"
	"github.com/spechtlabs/ai-gateway/pkg/store"
)

const (
	// maxBreaks is how many breaks a report lists.
	maxBreaks = 500

	// errorStatus is the first HTTP status that means an error.
	errorStatus = 400
)

// waitBounds are the upper bounds of the slots that first bytes are counted
// in, in milliseconds. One more slot follows for everything slower. Each
// bound is at most a quarter above the one before from 200 ms on, which is
// how exact a percentile read from them is. Stored rows count in these
// slots, so the list can only grow at its end.
func waitBounds() []int64 {
	return []int64{
		50, 100, 150, 200, 250, 300, 400, 500, 600, 800, 1_000, 1_250, 1_500, 2_000, 2_500, 3_000, 4_000, 5_000, 6_000, 8_000,
		10_000, 12_500, 15_000, 20_000, 25_000, 30_000, 40_000, 50_000, 60_000, 90_000, 120_000, 180_000, 300_000,
	}
}

// waitSlots is the number of slots: one for each bound and one beyond.
const waitSlots = 34

// waits counts first bytes in slots.
type waits [waitSlots]int64

func (counted *waits) add(millis, sign int64) {
	slot, _ := slices.BinarySearch(waitBounds(), millis)
	counted[slot] += sign
}

// percentile returns the wait that the given share of calls stayed under.
// Within a slot the calls are taken to be spread evenly. The last slot has
// no end, so its beginning is the answer there.
func (counted *waits) percentile(share float64) int64 {
	var total int64
	for _, count := range counted {
		total += max(count, 0)
	}

	if total == 0 {
		return 0
	}

	bounds, wanted, below := waitBounds(), share*float64(total), int64(0)

	for slot, count := range counted {
		count = max(count, 0)
		if count == 0 || float64(below+count) < wanted {
			below += count

			continue
		}

		if slot == len(bounds) {
			return bounds[slot-1]
		}

		start := int64(0)
		if slot > 0 {
			start = bounds[slot-1]
		}

		return start + int64(float64(bounds[slot]-start)*(wanted-float64(below))/float64(count))
	}

	return bounds[len(bounds)-1]
}

// The order of the counters in a minute.
func sides() []state.Side {
	return []state.Side{state.SideProvider, state.SideGateway, state.SideRule, state.SideRequest}
}

func failureKinds() []state.FailureKind {
	return []state.FailureKind{state.FailureRateLimit, state.FailureServer, state.FailureTimeout, state.FailureAuth, state.FailureStream}
}

// minute is what the requests of one minute add to one provider.
type minute struct {
	requests int64
	failed   [4]int64
	attempts int64
	kinds    [5]int64
	rescued  int64
	waits    waits
}

// spot identifies a row of health_minutes.
type spot struct {
	unix     int64
	upstream string
}

// route identifies a row of failovers_hourly.
type route struct {
	unix                  int64
	model, from, to, kind string
}

// moved is what requests add to a route.
type moved struct{ requests, lostMillis int64 }

// health collects what a batch of events changes.
type health struct {
	minutes map[spot]*minute
	routes  map[route]*moved
}

func (collected *health) minute(event row, upstream string) *minute {
	key := spot{unix: event.StartedAt.Truncate(time.Minute).Unix(), upstream: upstream}
	if collected.minutes[key] == nil {
		collected.minutes[key] = &minute{}
	}

	return collected.minutes[key]
}

// add counts a request, or takes it away again with the sign -1.
func (collected *health) add(event row, sign int64) {
	failed := event.Status >= errorStatus

	ended := collected.minute(event, event.Upstream)
	ended.requests += sign

	if side := slices.Index(sides(), event.Side); failed && side >= 0 {
		ended.failed[side] += sign
	}

	for _, attempt := range event.Tried {
		called := collected.minute(event, attempt.Upstream)
		called.attempts += sign

		if kind := slices.Index(failureKinds(), attempt.Kind); kind >= 0 {
			called.kinds[kind] += sign
		}

		if attempt.Kind != "" && !failed {
			called.rescued += sign
		}

		if answered(attempt) {
			called.waits.add(attempt.Millis, sign)
		}
	}

	collected.move(event, failed, sign)
}

// answered reports whether the provider began to answer, which is what the
// wait for the first byte is about. An answer that broke off later began.
func answered(attempt state.Attempt) bool {
	return attempt.Status > 0 && attempt.Status < errorStatus && (attempt.Kind == "" || attempt.Kind == state.FailureStream)
}

// move counts a request that called more than one provider.
func (collected *health) move(event row, failed bool, sign int64) {
	first := slices.IndexFunc(event.Tried, func(attempt state.Attempt) bool { return attempt.Kind != "" })
	if first < 0 || !slices.ContainsFunc(event.Tried, func(attempt state.Attempt) bool { return attempt.Upstream != event.Tried[first].Upstream }) {
		return
	}

	key := route{unix: event.StartedAt.Truncate(time.Hour).Unix(), model: event.Model, from: event.Tried[first].Upstream, kind: string(event.Tried[first].Kind)}
	if !failed {
		key.to = event.Upstream
	}

	if collected.routes[key] == nil {
		collected.routes[key] = &moved{}
	}

	collected.routes[key].requests += sign

	for _, attempt := range event.Tried {
		if attempt.Failed() {
			collected.routes[key].lostMillis += sign * attempt.Millis
		}
	}
}

const addMinute = `
	INSERT INTO health_minutes AS kept (
		minute, upstream, requests, failed_provider, failed_gateway, failed_rule, failed_request, attempts,
		failed_rate_limit, failed_server_error, failed_timeout, failed_auth, failed_stream, rescued, first_byte)
	VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)
	ON CONFLICT (minute, upstream) DO UPDATE SET
		requests            = kept.requests + excluded.requests,
		failed_provider     = kept.failed_provider + excluded.failed_provider,
		failed_gateway      = kept.failed_gateway + excluded.failed_gateway,
		failed_rule         = kept.failed_rule + excluded.failed_rule,
		failed_request      = kept.failed_request + excluded.failed_request,
		attempts            = kept.attempts + excluded.attempts,
		failed_rate_limit   = kept.failed_rate_limit + excluded.failed_rate_limit,
		failed_server_error = kept.failed_server_error + excluded.failed_server_error,
		failed_timeout      = kept.failed_timeout + excluded.failed_timeout,
		failed_auth         = kept.failed_auth + excluded.failed_auth,
		failed_stream       = kept.failed_stream + excluded.failed_stream,
		rescued             = kept.rescued + excluded.rescued,
		first_byte          = ARRAY(
			SELECT coalesce(old.count, 0) + coalesce(new.count, 0)
			FROM unnest(kept.first_byte) WITH ORDINALITY AS old (count, slot)
			FULL JOIN unnest(excluded.first_byte) WITH ORDINALITY AS new (count, slot) USING (slot)
			ORDER BY slot)`

const addRoute = `
	INSERT INTO failovers_hourly AS kept (hour, model, from_upstream, to_upstream, kind, requests, lost_ms)
	VALUES ($1, $2, $3, $4, $5, $6, $7)
	ON CONFLICT (hour, model, from_upstream, to_upstream, kind) DO UPDATE SET
		requests = kept.requests + excluded.requests, lost_ms = kept.lost_ms + excluded.lost_ms`

// saveHealth adds what changed to the tables behind the provider page. A
// correction takes away what the event counted before.
func saveHealth(ctx context.Context, transaction pgx.Tx, changes []change) error {
	collected := &health{minutes: map[spot]*minute{}, routes: map[route]*moved{}}

	for _, changed := range changes {
		if changed.corrected {
			collected.add(changed.old, -1)
		}

		collected.add(changed.current, 1)
	}

	batch := &pgx.Batch{}

	// Sorted, so that two workers take the rows in the same order.
	spots := slices.SortedFunc(maps.Keys(collected.minutes), func(left, right spot) int {
		return cmp.Or(cmp.Compare(left.unix, right.unix), cmp.Compare(left.upstream, right.upstream))
	})
	for _, key := range spots {
		added := collected.minutes[key]
		if *added == (minute{}) {
			continue
		}

		batch.Queue(addMinute, time.Unix(key.unix, 0), key.upstream, added.requests, added.failed[0], added.failed[1], added.failed[2], added.failed[3],
			added.attempts, added.kinds[0], added.kinds[1], added.kinds[2], added.kinds[3], added.kinds[4], added.rescued, added.waits[:])
	}

	routes := slices.SortedFunc(maps.Keys(collected.routes), func(left, right route) int {
		return cmp.Or(cmp.Compare(left.unix, right.unix), cmp.Compare(left.model, right.model), cmp.Compare(left.from, right.from),
			cmp.Compare(left.to, right.to), cmp.Compare(left.kind, right.kind))
	})
	for _, key := range routes {
		if added := collected.routes[key]; *added != (moved{}) {
			batch.Queue(addRoute, time.Unix(key.unix, 0), key.model, key.from, key.to, key.kind, added.requests, added.lostMillis)
		}
	}

	return transaction.SendBatch(ctx, batch).Close()
}

// SaveBreaks implements store.Worker.
func (database *Database) SaveBreaks(ctx context.Context, breaks []state.Break) humane.Error {
	batch := &pgx.Batch{}
	for _, taken := range breaks {
		if !taken.ClosedAt.IsZero() {
			batch.Queue(`UPDATE breaks SET closed_at = $1 WHERE upstream = $2 AND model_id = $3 AND opened_at = $4 AND closed_at IS NULL`,
				taken.ClosedAt, cleanText(taken.Upstream), cleanText(taken.ModelID), taken.OpenedAt)

			continue
		}

		batch.Queue(`
			INSERT INTO breaks (opened_at, until, failures, status, upstream, model_id, model, kind, message, request_id)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
			ON CONFLICT (upstream, model_id, opened_at) DO UPDATE SET
				until = EXCLUDED.until, failures = EXCLUDED.failures, status = EXCLUDED.status, kind = EXCLUDED.kind,
				message = EXCLUDED.message, request_id = EXCLUDED.request_id
			WHERE EXCLUDED.until > breaks.until`,
			taken.OpenedAt, taken.Until, taken.Failures, taken.Status, cleanText(taken.Upstream), cleanText(taken.ModelID), cleanText(taken.Model),
			cleanText(string(taken.Kind)), cleanText(taken.Message), cleanText(taken.RequestID))
	}

	if saveErr := database.pool.SendBatch(ctx, batch).Close(); saveErr != nil {
		return humane.Wrap(saveErr, "The history of the upstreams could not be stored.", advice)
	}

	return nil
}

// Health implements store.Reader.
func (database *Database) Health(ctx context.Context, filter store.HealthFilter) (v1alpha1.HealthReport, humane.Error) {
	report := v1alpha1.HealthReport{From: filter.From.UTC(), To: filter.To.UTC(), StepSeconds: int64(filter.Step / time.Second)}

	buckets, bucketsErr := database.healthBuckets(ctx, filter)
	if bucketsErr != nil {
		return report, humane.Wrap(bucketsErr, "The health of the upstreams could not be read.", advice)
	}

	failovers, failoversErr := database.failovers(ctx, filter)
	if failoversErr != nil {
		return report, humane.Wrap(failoversErr, "The failovers could not be read.", advice)
	}

	breaks, breaksErr := database.breaks(ctx, filter)
	if breaksErr != nil {
		return report, humane.Wrap(breaksErr, "The history of the upstreams could not be read.", advice)
	}

	refusals, refusalsErr := database.refusals(ctx, filter)
	if refusalsErr != nil {
		return report, humane.Wrap(refusalsErr, "The refused requests could not be read.", advice)
	}

	report.Buckets, report.Failovers, report.Breaks = refusals.into(buckets, int64(filter.Step/time.Second)), failovers, breaks
	report.Refusals = refusals.byCode()

	return report, nil
}

// healthBuckets adds the minutes up to steps. Postgres can't add arrays up
// by itself, and a week of minutes is small enough to do it here.
func (database *Database) healthBuckets(ctx context.Context, filter store.HealthFilter) ([]v1alpha1.HealthBucket, error) {
	rows, queryErr := database.pool.Query(ctx, `
		SELECT minute, upstream, requests, failed_provider, failed_gateway, failed_rule, failed_request, attempts,
		       failed_rate_limit, failed_server_error, failed_timeout, failed_auth, failed_stream, rescued, first_byte
		FROM health_minutes WHERE minute >= $1 AND minute < $2`, filter.From, filter.To)
	if queryErr != nil {
		return nil, queryErr
	}

	type read struct {
		at     time.Time
		bucket v1alpha1.HealthBucket
		slots  []int64
	}

	minutes, collectErr := pgx.CollectRows(rows, func(found pgx.CollectableRow) (read, error) {
		var one read

		scanErr := found.Scan(&one.at, &one.bucket.Upstream, &one.bucket.Requests, &one.bucket.Failed.Provider, &one.bucket.Failed.Gateway,
			&one.bucket.Failed.Rule, &one.bucket.Failed.Request, &one.bucket.Attempts, &one.bucket.FailedAttempts.RateLimit,
			&one.bucket.FailedAttempts.ServerError, &one.bucket.FailedAttempts.Timeout, &one.bucket.FailedAttempts.Auth,
			&one.bucket.FailedAttempts.Stream, &one.bucket.Rescued, &one.slots)

		return one, scanErr
	})
	if collectErr != nil {
		return nil, collectErr
	}

	type step struct {
		bucket v1alpha1.HealthBucket
		waits  waits
	}

	steps, seconds := map[spot]*step{}, int64(filter.Step/time.Second)

	for _, one := range minutes {
		// Steps start at multiples of their length since the Unix epoch.
		// Truncate counts from the year 1, which differs for steps that
		// don't divide a day.
		key := spot{unix: one.at.Unix() - one.at.Unix()%seconds, upstream: one.bucket.Upstream}

		if steps[key] == nil {
			steps[key] = &step{bucket: v1alpha1.HealthBucket{Start: time.Unix(key.unix, 0).UTC(), Upstream: key.upstream}}
		}

		sum := steps[key]
		addBucket(&sum.bucket, one.bucket)

		for slot, count := range one.slots[:min(len(one.slots), waitSlots)] {
			sum.waits[slot] += count
		}
	}

	keys := slices.SortedFunc(maps.Keys(steps), func(left, right spot) int {
		return cmp.Or(cmp.Compare(left.unix, right.unix), cmp.Compare(left.upstream, right.upstream))
	})

	buckets := make([]v1alpha1.HealthBucket, 0, len(keys))
	for _, key := range keys {
		sum := steps[key]
		sum.bucket.FirstByteP50Millis, sum.bucket.FirstByteP95Millis = sum.waits.percentile(half), sum.waits.percentile(most)
		buckets = append(buckets, sum.bucket)
	}

	return buckets, nil
}

// The shares of the two percentiles.
const (
	half = 0.5
	most = 0.95
)

func addBucket(sum *v1alpha1.HealthBucket, read v1alpha1.HealthBucket) {
	sum.Requests += read.Requests
	sum.Failed.Provider += read.Failed.Provider
	sum.Failed.Gateway += read.Failed.Gateway
	sum.Failed.Rule += read.Failed.Rule
	sum.Failed.Request += read.Failed.Request
	sum.Attempts += read.Attempts
	sum.FailedAttempts.RateLimit += read.FailedAttempts.RateLimit
	sum.FailedAttempts.ServerError += read.FailedAttempts.ServerError
	sum.FailedAttempts.Timeout += read.FailedAttempts.Timeout
	sum.FailedAttempts.Auth += read.FailedAttempts.Auth
	sum.FailedAttempts.Stream += read.FailedAttempts.Stream
	sum.Rescued += read.Rescued
}

func (database *Database) failovers(ctx context.Context, filter store.HealthFilter) ([]v1alpha1.Failover, error) {
	// The table is by the hour, so the hours the span touches count whole.
	rows, queryErr := database.pool.Query(ctx, `
		SELECT model, from_upstream, to_upstream, kind, sum(requests)::bigint, sum(lost_ms)::bigint
		FROM failovers_hourly WHERE hour >= date_trunc('hour', $1::timestamptz) AND hour < $2
		GROUP BY model, from_upstream, to_upstream, kind
		HAVING sum(requests) > 0
		ORDER BY sum(requests) DESC, model, from_upstream, to_upstream, kind`, filter.From, filter.To)
	if queryErr != nil {
		return nil, queryErr
	}

	failovers, collectErr := pgx.CollectRows(rows, func(found pgx.CollectableRow) (v1alpha1.Failover, error) {
		var failover v1alpha1.Failover

		scanErr := found.Scan(&failover.Model, &failover.From, &failover.To, &failover.Kind, &failover.Requests, &failover.LostMillis)

		return failover, scanErr
	})

	if failovers == nil {
		failovers = []v1alpha1.Failover{}
	}

	return failovers, collectErr
}

func (database *Database) breaks(ctx context.Context, filter store.HealthFilter) ([]v1alpha1.Break, error) {
	rows, queryErr := database.pool.Query(ctx, `
		SELECT upstream, model, opened_at, until, closed_at, kind, failures, status, message, request_id
		FROM breaks WHERE COALESCE(closed_at, 'infinity') > $1 AND opened_at < $2
		ORDER BY opened_at DESC, upstream, model_id LIMIT $3`, filter.From, filter.To, maxBreaks)
	if queryErr != nil {
		return nil, queryErr
	}

	breaks, collectErr := pgx.CollectRows(rows, func(found pgx.CollectableRow) (v1alpha1.Break, error) {
		var taken v1alpha1.Break

		scanErr := found.Scan(&taken.Upstream, &taken.Model, &taken.OpenedAt, &taken.Until, &taken.ClosedAt, &taken.Kind, &taken.Failures,
			&taken.LastStatus, &taken.LastMessage, &taken.LastRequestID)
		taken.OpenedAt, taken.Until = taken.OpenedAt.UTC(), taken.Until.UTC()

		if taken.ClosedAt != nil {
			*taken.ClosedAt = taken.ClosedAt.UTC()
		}

		return taken, scanErr
	})

	if breaks == nil {
		breaks = []v1alpha1.Break{}
	}

	return breaks, collectErr
}
