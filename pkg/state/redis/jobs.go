package redis

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/metering/cost"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

const (
	// eventGroup is the consumer group of the workers.
	eventGroup = "workers"

	// takeOverAfter is how long a worker may hold events before another
	// one takes them.
	takeOverAfter = 10 * time.Second

	// keepTotals is how many days of totals stay.
	keepTotals = 62 * 24 * time.Hour
)

// Ready implements state.Jobs.
func (store *Store) Ready(ctx context.Context) (bool, humane.Error) {
	found, existsErr := store.client.Exists(ctx, keyReady).Result()
	if existsErr != nil {
		return false, humane.Wrap(existsErr, "The state could not be checked.", advice)
	}

	return found == 1, nil
}

// Restore implements state.Jobs. Everything appears at once, with the marker.
// When the marker is there already, another worker was faster, and requests
// may have been charged since. What this one read is older than that, so
// nothing is written.
func (store *Store) Restore(ctx context.Context, restored state.Restored) humane.Error {
	watchErr := store.client.Watch(ctx, func(transaction *redis.Tx) error {
		found, existsErr := transaction.Exists(ctx, keyReady).Result()
		if existsErr != nil || found == 1 {
			return existsErr //nolint:wrapcheck // Wrapped below.
		}

		return store.fill(ctx, transaction, restored)
	}, keyReady)
	if watchErr != nil && !errors.Is(watchErr, redis.TxFailedErr) {
		return humane.Wrap(watchErr, "The state could not be restored.", advice)
	}

	return nil
}

func (store *Store) fill(ctx context.Context, transaction *redis.Tx, restored state.Restored) error {
	_, pipeErr := transaction.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
		restoreSpends(ctx, pipe, restored.Spends, store.clock().Unix())

		for user, reason := range restored.Blocked {
			pipe.HSet(ctx, keyBlocked, user, reason)
		}

		for day, total := range restored.Totals {
			pipe.HSet(ctx, keyTotals, day, int64(total))
		}

		pipe.Set(ctx, keyReady, 1, 0)

		return nil
	})

	return pipeErr //nolint:wrapcheck // Restore wraps it, and has to recognize a transaction that lost.
}

// waitingPage is how many waiting events one read returns.
const waitingPage = 1000

// Remaining implements state.Jobs.
func (store *Store) Remaining(ctx context.Context) ([]state.Charged, humane.Error) {
	var waiting []state.Charged

	for from := "-"; ; {
		messages, readErr := store.client.XRangeN(ctx, keyEvents, from, "+", waitingPage).Result()
		if readErr != nil {
			return nil, humane.Wrap(readErr, "The waiting events could not be read.", advice)
		}

		events, decodeErr := decodeEvents(messages)
		if decodeErr != nil {
			return nil, decodeErr
		}

		waiting = append(waiting, events...)

		if len(messages) < waitingPage {
			return waiting, nil
		}

		from = "(" + messages[len(messages)-1].ID
	}
}

func restoreSpends(ctx context.Context, pipe redis.Pipeliner, spends []state.Spend, now int64) {
	for _, spend := range spends {
		expires := time.Unix(spend.Charge.End, 0).Add(sessionLife)
		key := fmt.Sprintf("aigw:spend:%s:%d:%s", spend.Charge.Budget, spend.Charge.Start, spend.User)

		pipe.Set(ctx, key, int64(spend.Spent), 0)
		pipe.ExpireAt(ctx, key, expires)

		if spend.Granted > 0 {
			pipe.Set(ctx, key+":granted", int64(spend.Granted), 0)
			pipe.ExpireAt(ctx, key+":granted", expires)
		}

		if left := spend.Charge.End - now; spend.Session && left > 0 {
			pipe.Set(ctx, "aigw:window:"+spend.Charge.Budget+":"+spend.User, spend.Charge.Start, time.Duration(left)*time.Second)
		}
	}
}

// Orphans implements state.Jobs.
func (store *Store) Orphans(ctx context.Context) ([]state.Settlement, humane.Error) {
	replicas, listErr := store.client.SMembers(ctx, keyReplicas).Result()
	if listErr != nil {
		return nil, humane.Wrap(listErr, "The replicas could not be listed.", advice)
	}

	var orphans []state.Settlement

	for _, replica := range replicas {
		found, findErr := store.orphansOf(ctx, replica)
		if findErr != nil {
			return nil, findErr
		}

		orphans = append(orphans, found...)
	}

	return orphans, nil
}

// orphansOf returns the requests of one replica if its lease is gone.
func (store *Store) orphansOf(ctx context.Context, replica string) ([]state.Settlement, humane.Error) {
	alive, aliveErr := store.client.Exists(ctx, keyLease(replica)).Result()
	if aliveErr != nil {
		return nil, humane.Wrap(aliveErr, "A replica's lease could not be read.", advice)
	}

	if alive == 1 {
		return nil, nil
	}

	records, readErr := store.client.HGetAll(ctx, keyInflight(replica)).Result()
	if readErr != nil {
		return nil, humane.Wrap(readErr, "The requests of a dead replica could not be read.", advice)
	}

	orphans := make([]state.Settlement, 0, len(records))

	for _, record := range records {
		orphan, decodeErr := decodeOrphan(record)
		if decodeErr != nil {
			return nil, humane.Wrap(decodeErr, "The record of a request in flight is damaged.", "Check that all replicas run compatible versions.")
		}

		orphan.Replica = replica
		orphans = append(orphans, orphan)
	}

	if len(orphans) == 0 {
		keys := []string{keyLease(replica), keyInflight(replica), keyReplicas}
		if forgetErr := store.forget.Run(ctx, store.client, keys, replica).Err(); forgetErr != nil {
			return nil, humane.Wrap(forgetErr, "A dead replica could not be removed.", advice)
		}
	}

	return orphans, nil
}

// decodeOrphan reads a record: what the request holds, a line break, and its
// event. After a failover, the upstream in the first part is the right one.
func decodeOrphan(record string) (state.Settlement, humane.Error) {
	held, encodedEvent, _ := strings.Cut(record, "\n")

	var (
		facts struct {
			Estimate cost.Micros     `json:"estimate"`
			Chosen   state.Candidate `json:"chosen"`
		}
		event state.Event
	)

	if decodeErr := json.Unmarshal([]byte(held), &facts); decodeErr != nil {
		return state.Settlement{}, humane.Wrap(decodeErr, "The first part can't be read.", adviceBug)
	}

	if decodeErr := json.NewDecoder(bytes.NewReader([]byte(encodedEvent))).Decode(&event); decodeErr != nil {
		return state.Settlement{}, humane.Wrap(decodeErr, "The event can't be read.", adviceBug)
	}

	event.Upstream, event.ModelID = facts.Chosen.Upstream, facts.Chosen.ModelID
	event.Cost = facts.Estimate
	event.Kind = state.KindEstimated
	event.Error = "replica_lost"

	return state.Settlement{Event: event}, nil
}

// Events implements state.Jobs.
func (store *Store) Events(ctx context.Context, worker string, count int64, wait time.Duration) ([]state.Charged, humane.Error) {
	messages, _, claimErr := store.client.XAutoClaim(ctx, &redis.XAutoClaimArgs{
		Stream: keyEvents, Group: eventGroup, Consumer: worker, MinIdle: takeOverAfter, Start: "0", Count: count,
	}).Result()
	if redis.HasErrorPrefix(claimErr, "NOGROUP") {
		createErr := store.client.XGroupCreateMkStream(ctx, keyEvents, eventGroup, "0").Err()
		if createErr != nil && !redis.HasErrorPrefix(createErr, "BUSYGROUP") {
			return nil, humane.Wrap(createErr, "The event stream could not be set up.", advice)
		}

		return nil, nil
	}

	if claimErr != nil {
		return nil, humane.Wrap(claimErr, "The events of other workers could not be read.", advice)
	}

	if len(messages) == 0 {
		streams, readErr := store.client.XReadGroup(ctx, &redis.XReadGroupArgs{
			Group: eventGroup, Consumer: worker, Streams: []string{keyEvents, ">"}, Count: count, Block: wait,
		}).Result()
		if errors.Is(readErr, redis.Nil) {
			return nil, nil
		}

		if readErr != nil {
			return nil, humane.Wrap(readErr, "The events could not be read.", advice)
		}

		messages = streams[0].Messages
	}

	return decodeEvents(messages)
}

func decodeEvents(messages []redis.XMessage) ([]state.Charged, humane.Error) {
	events := make([]state.Charged, 0, len(messages))

	for _, message := range messages {
		text := func(name string) string {
			value, _ := message.Values[name].(string)

			return value
		}

		event := state.Charged{ID: message.ID}

		difference, parseErr := strconv.ParseInt(text("difference"), 10, 64)
		event.Difference = cost.Micros(difference)

		if decodeErr := errors.Join(parseErr, json.Unmarshal([]byte(text("charges")), &event.Charges), json.Unmarshal([]byte(text("event")), &event.Event)); decodeErr != nil {
			return nil, humane.Wrap(decodeErr, fmt.Sprintf("The usage event %s is damaged.", message.ID), "Check that all replicas run compatible versions.")
		}

		events = append(events, event)
	}

	return events, nil
}

// Acknowledge implements state.Jobs.
func (store *Store) Acknowledge(ctx context.Context, identifiers []string) humane.Error {
	if len(identifiers) == 0 {
		return nil
	}

	_, pipeErr := store.client.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
		pipe.XAck(ctx, keyEvents, eventGroup, identifiers...)
		pipe.XDel(ctx, keyEvents, identifiers...)

		return nil
	})
	if pipeErr != nil {
		return humane.Wrap(pipeErr, "The events could not be acknowledged.", advice)
	}

	return nil
}

// Breaks implements state.Jobs.
func (store *Store) Breaks(ctx context.Context, count int64) ([]state.Break, humane.Error) {
	entries, readErr := store.client.XRangeN(ctx, keyBreaks, "-", "+", count).Result()
	if readErr != nil {
		return nil, humane.Wrap(readErr, "The history of the upstreams could not be read.", advice)
	}

	breaks := make([]state.Break, 0, len(entries))
	for _, entry := range entries {
		breaks = append(breaks, newBreak(entry))
	}

	return breaks, nil
}

func newBreak(entry redis.XMessage) state.Break {
	text := func(name string) string {
		value, _ := entry.Values[name].(string)

		return value
	}
	number := func(name string) int64 {
		// A field that isn't a number counts as 0.
		value, _ := strconv.ParseInt(text(name), 10, 64)

		return value
	}

	taken := state.Break{
		ID: entry.ID, Upstream: text("upstream"), ModelID: text("modelId"), Model: text("model"),
		OpenedAt: time.Unix(number("openedAt"), 0).UTC(), Until: time.Unix(number("until"), 0).UTC(),
		Kind: state.FailureKind(text("kind")), Failures: number("failures"), Status: int(number("status")),
		Message: text("message"), RequestID: text("requestId"),
	}

	if closed := number("closedAt"); closed > 0 {
		taken.ClosedAt, taken.Until = time.Unix(closed, 0).UTC(), time.Time{}
	}

	return taken
}

// ForgetBreaks implements state.Jobs.
func (store *Store) ForgetBreaks(ctx context.Context, identifiers []string) humane.Error {
	if len(identifiers) == 0 {
		return nil
	}

	if deleteErr := store.client.XDel(ctx, keyBreaks, identifiers...).Err(); deleteErr != nil {
		return humane.Wrap(deleteErr, "The stored history of the upstreams could not be removed.", advice)
	}

	return nil
}

// refusalSeparator parts a field of the refusals. A code, a side and the
// name of a process don't contain it.
const refusalSeparator = "|"

// Refused implements state.Counts. It is one command however many counts.
func (store *Store) Refused(ctx context.Context, source string, counts []state.Refusal) humane.Error {
	if len(counts) == 0 {
		return nil
	}

	values := make([]any, 0, 2*len(counts))
	for _, count := range counts {
		field := strings.Join([]string{strconv.FormatInt(count.Minute, 10), string(count.Side), count.Code, source}, refusalSeparator)
		values = append(values, field, count.Count)
	}

	if setErr := store.client.HSet(ctx, keyRefusals, values...).Err(); setErr != nil {
		return humane.Wrap(setErr, "The refused requests could not be counted.", advice)
	}

	return nil
}

// Refusals implements state.Jobs.
func (store *Store) Refusals(ctx context.Context) ([]state.Refusal, humane.Error) {
	fields, readErr := store.client.HGetAll(ctx, keyRefusals).Result()
	if readErr != nil {
		return nil, humane.Wrap(readErr, "The refused requests could not be read.", advice)
	}

	refusals := make([]state.Refusal, 0, len(fields))

	for field, value := range fields {
		parts := strings.SplitN(field, refusalSeparator, 4) //nolint:mnd // Minute, side, code and source.
		minute, minuteErr := strconv.ParseInt(parts[0], 10, 64)
		count, countErr := strconv.ParseInt(value, 10, 64)

		// A field that nobody of this version wrote is left alone.
		if len(parts) != 4 || minuteErr != nil || countErr != nil { //nolint:mnd // As above.
			continue
		}

		refusals = append(refusals, state.Refusal{Minute: minute, Side: state.Side(parts[1]), Code: parts[2], Source: parts[3], Count: count})
	}

	return refusals, nil
}

// ForgetRefusals implements state.Jobs.
func (store *Store) ForgetRefusals(ctx context.Context, before time.Time) humane.Error {
	fields, readErr := store.client.HKeys(ctx, keyRefusals).Result()
	if readErr != nil {
		return humane.Wrap(readErr, "The refused requests could not be read.", advice)
	}

	var old []string

	for _, field := range fields {
		minute, _, _ := strings.Cut(field, refusalSeparator)
		if at, parseErr := strconv.ParseInt(minute, 10, 64); parseErr == nil && at < before.Unix() {
			old = append(old, field)
		}
	}

	if len(old) == 0 {
		return nil
	}

	if deleteErr := store.client.HDel(ctx, keyRefusals, old...).Err(); deleteErr != nil {
		return humane.Wrap(deleteErr, "Old counts of refused requests could not be removed.", advice)
	}

	return nil
}

// Backlog implements state.Jobs.
func (store *Store) Backlog(ctx context.Context) (int64, time.Duration, humane.Error) {
	waiting, lengthErr := store.client.XLen(ctx, keyEvents).Result()
	oldest, rangeErr := store.client.XRangeN(ctx, keyEvents, "-", "+", 1).Result()

	if readErr := errors.Join(lengthErr, rangeErr); readErr != nil {
		return 0, 0, humane.Wrap(readErr, "The waiting events could not be counted.", advice)
	}

	if len(oldest) == 0 {
		return waiting, 0, nil
	}

	milliseconds, _, _ := strings.Cut(oldest[0].ID, "-")

	written, parseErr := strconv.ParseInt(milliseconds, 10, 64)
	if parseErr != nil {
		return 0, 0, humane.Wrap(parseErr, "The ID of an event can't be read.", adviceBug)
	}

	return waiting, max(0, store.clock().Sub(time.UnixMilli(written))), nil
}

// Eviction implements state.Jobs. It reads INFO, which a managed Redis
// answers, and not CONFIG, which most of them refuse.
func (store *Store) Eviction(ctx context.Context) (string, humane.Error) {
	const field = "maxmemory_policy:"

	info, infoErr := store.client.Info(ctx, "memory").Result()
	if infoErr != nil {
		return "", humane.Wrap(infoErr, "Redis didn't say what it does when its memory is full.", advice)
	}

	for line := range strings.Lines(info) {
		if policy, found := strings.CutPrefix(line, field); found {
			return strings.TrimSpace(policy), nil
		}
	}

	return "", humane.New("Redis didn't say what it does when its memory is full.", "Check by hand that its `maxmemory-policy` is `noeviction`.")
}

// Lock implements state.Jobs.
func (store *Store) Lock(ctx context.Context, job, worker string, lease time.Duration) (bool, humane.Error) {
	held, lockErr := store.lock.Run(ctx, store.client, []string{"aigw:lock:" + job}, worker, lease.Milliseconds()).Int()
	if lockErr != nil {
		return false, humane.Wrap(lockErr, "The lock for a job could not be taken.", advice)
	}

	return held == 1, nil
}

// TrimTotals removes the totals of days long past.
func (store *Store) TrimTotals(ctx context.Context) humane.Error {
	days, readErr := store.client.HKeys(ctx, keyTotals).Result()
	if readErr != nil {
		return humane.Wrap(readErr, "The totals could not be read.", advice)
	}

	oldest := store.clock().Add(-keepTotals).UTC().Format(time.DateOnly)

	for _, day := range days {
		if day >= oldest {
			continue
		}

		if deleteErr := store.client.HDel(ctx, keyTotals, day).Err(); deleteErr != nil {
			return humane.Wrap(deleteErr, "An old total could not be removed.", advice)
		}
	}

	return nil
}
