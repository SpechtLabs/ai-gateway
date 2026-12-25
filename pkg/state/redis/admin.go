package redis

import (
	"context"
	"crypto/rand"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// argNow is the time in the arguments of a script.
const argNow = "now"

// maxExamples is how many examples a counter remembers per field.
const maxExamples = 5

// Budgets implements state.Admin.
func (store *Store) Budgets(ctx context.Context, user string, budgets []state.Budget, now time.Time) ([]state.BudgetState, humane.Error) {
	if len(budgets) == 0 {
		return nil, nil
	}

	var states []state.BudgetState
	if runErr := store.run(ctx, store.budgets, &states, map[string]any{argNow: now.Unix(), "user": user, "budgets": budgets}); runErr != nil {
		return nil, humane.Wrap(runErr, "The budgets could not be read.", advice)
	}

	return states, nil
}

// Grant implements state.Admin.
func (store *Store) Grant(ctx context.Context, user string, budget state.Budget, amountMicros int64, now time.Time) (time.Time, humane.Error) {
	var end int64

	runErr := store.run(ctx, store.grant, &end, map[string]any{argNow: now.Unix(), "user": user, "budgets": []state.Budget{budget}, "amount": amountMicros, "id": rand.Text()})
	if runErr != nil {
		return time.Time{}, humane.Wrap(runErr, "The budget could not be raised.", advice)
	}

	return time.Unix(end, 0), nil
}

// Block implements state.Admin.
func (store *Store) Block(ctx context.Context, user, reason string) humane.Error {
	if setErr := store.client.HSet(ctx, keyBlocked, user, reason).Err(); setErr != nil {
		return humane.Wrap(setErr, "The user could not be blocked.", advice)
	}

	return nil
}

// Unblock implements state.Admin.
func (store *Store) Unblock(ctx context.Context, user string) humane.Error {
	if deleteErr := store.client.HDel(ctx, keyBlocked, user).Err(); deleteErr != nil {
		return humane.Wrap(deleteErr, "The user could not be unblocked.", advice)
	}

	return nil
}

// Health implements state.Admin.
func (store *Store) Health(ctx context.Context, candidates []state.Candidate, now time.Time) ([]state.CandidateHealth, humane.Error) {
	if len(candidates) == 0 {
		return nil, nil
	}

	var health []state.CandidateHealth
	if runErr := store.run(ctx, store.health, &health, map[string]any{argNow: now.Unix(), "candidates": candidates}); runErr != nil {
		return nil, humane.Wrap(runErr, "The health of the upstreams could not be read.", advice)
	}

	return health, nil
}

// Put implements state.Admin.
func (store *Store) Put(ctx context.Context, key string, value []byte, keep time.Duration) humane.Error {
	if setErr := store.client.Set(ctx, "aigw:value:"+key, value, keep).Err(); setErr != nil {
		return humane.Wrap(setErr, "A value could not be stored.", advice)
	}

	return nil
}

var (
	_ state.Shared  = (*Store)(nil)
	_ state.Tally   = (*Store)(nil)
	_ state.Mailbox = (*Store)(nil)
	_ state.Keyring = (*Store)(nil)
	_ state.Feed    = (*Store)(nil)
)

const (
	// feedKey is the stream of news, feedLength about how many pieces it
	// keeps, and feedBatch how many one call reads.
	feedKey    = "aigw:news"
	feedLength = 1000
	feedBatch  = 200

	// feedStart is the cursor before any news.
	feedStart = "0-0"
)

// Announce implements state.Feed.
func (store *Store) Announce(ctx context.Context, news []byte) humane.Error {
	addErr := store.client.XAdd(ctx, &redis.XAddArgs{Stream: feedKey, MaxLen: feedLength, Approx: true, Values: map[string]any{"news": news}}).Err()
	if addErr != nil {
		return humane.Wrap(addErr, "A piece of news for the replicas could not be announced.", advice)
	}

	return nil
}

// News implements state.Feed.
func (store *Store) News(ctx context.Context, cursor string) ([][]byte, string, humane.Error) {
	if cursor == "" {
		last, lastErr := store.client.XRevRangeN(ctx, feedKey, "+", "-", 1).Result()
		if lastErr != nil {
			return nil, "", humane.Wrap(lastErr, "The news for the replicas could not be read.", advice)
		}

		if len(last) == 0 {
			return nil, feedStart, nil
		}

		return nil, last[0].ID, nil
	}

	entries, readErr := store.client.XRangeN(ctx, feedKey, "("+cursor, "+", feedBatch).Result()
	if readErr != nil {
		return nil, cursor, humane.Wrap(readErr, "The news for the replicas could not be read.", advice)
	}

	news := make([][]byte, 0, len(entries))

	for _, entry := range entries {
		cursor = entry.ID

		if text, held := entry.Values["news"].(string); held {
			news = append(news, []byte(text))
		}
	}

	return news, cursor, nil
}

const (
	// keyringIndex is the set of the IDs of the published keys, and
	// keyringPrefix is in front of each key's own entry.
	keyringIndex  = "aigw:keys"
	keyringPrefix = "aigw:key:"
)

// PublishKey implements state.Keyring.
func (store *Store) PublishKey(ctx context.Context, id string, key []byte, keep time.Duration) humane.Error {
	pipe := store.client.Pipeline()
	pipe.Set(ctx, keyringPrefix+id, key, keep)
	pipe.SAdd(ctx, keyringIndex, id)

	if _, pipeErr := pipe.Exec(ctx); pipeErr != nil {
		return humane.Wrap(pipeErr, "A public key could not be published.", advice)
	}

	return nil
}

// PublishedKeys implements state.Keyring. An ID whose key has gone is taken
// out of the index on the way.
func (store *Store) PublishedKeys(ctx context.Context) (map[string][]byte, humane.Error) {
	ids, listErr := store.client.SMembers(ctx, keyringIndex).Result()
	if listErr != nil {
		return nil, humane.Wrap(listErr, "The published keys could not be listed.", advice)
	}

	if len(ids) == 0 {
		return map[string][]byte{}, nil
	}

	names := make([]string, len(ids))
	for index, id := range ids {
		names[index] = keyringPrefix + id
	}

	values, readErr := store.client.MGet(ctx, names...).Result()
	if readErr != nil {
		return nil, humane.Wrap(readErr, "The published keys could not be read.", advice)
	}

	keys, gone := make(map[string][]byte, len(ids)), []any{}

	for index, value := range values {
		if text, held := value.(string); held {
			keys[ids[index]] = []byte(text)

			continue
		}

		gone = append(gone, ids[index])
	}

	if len(gone) > 0 {
		// Whether this works changes nothing about the answer.
		_ = store.client.SRem(ctx, keyringIndex, gone...).Err()
	}

	return keys, nil
}

// Post implements state.Mailbox.
func (store *Store) Post(ctx context.Context, key string, message []byte, keep time.Duration) humane.Error {
	pipe := store.client.Pipeline()
	pipe.RPush(ctx, "aigw:mail:"+key, message)
	pipe.Expire(ctx, "aigw:mail:"+key, keep)

	if _, pipeErr := pipe.Exec(ctx); pipeErr != nil {
		return humane.Wrap(pipeErr, "A message for another replica could not be left.", advice)
	}

	return nil
}

// Pick implements state.Mailbox.
func (store *Store) Pick(ctx context.Context, key string) ([]byte, humane.Error) {
	message, popErr := store.client.LPop(ctx, "aigw:mail:"+key).Bytes()

	switch {
	case errors.Is(popErr, redis.Nil):
		return nil, nil
	case popErr != nil:
		return nil, humane.Wrap(popErr, "A message of another replica could not be read.", advice)
	}

	return message, nil
}

// Hit implements state.Tally.
func (store *Store) Hit(ctx context.Context, key string, keep time.Duration) (int64, humane.Error) {
	pipe := store.client.Pipeline()
	count := pipe.Incr(ctx, "aigw:tally:"+key)
	pipe.Expire(ctx, "aigw:tally:"+key, keep)

	if _, pipeErr := pipe.Exec(ctx); pipeErr != nil {
		return 0, humane.Wrap(pipeErr, "A count could not be raised.", advice)
	}

	return count.Val(), nil
}

// PutNew implements state.Shared.
func (store *Store) PutNew(ctx context.Context, key string, value []byte, keep time.Duration) ([]byte, humane.Error) {
	// With NX and GET the answer is the value that was there, and nothing
	// if this one was stored.
	first, setErr := store.client.SetArgs(ctx, "aigw:value:"+key, value, redis.SetArgs{Mode: "NX", Get: true, TTL: keep}).Bytes()
	if errors.Is(setErr, redis.Nil) {
		return value, nil
	}

	if setErr != nil {
		return nil, humane.Wrap(setErr, "A value could not be stored.", advice)
	}

	return first, nil
}

// Extend implements state.Shared.
func (store *Store) Extend(ctx context.Context, key string, keep time.Duration) humane.Error {
	if expireErr := store.client.Expire(ctx, "aigw:value:"+key, keep).Err(); expireErr != nil {
		return humane.Wrap(expireErr, "A value could not be kept for longer.", advice)
	}

	return nil
}

// newForgetValueScript removes a key that holds the given value.
func newForgetValueScript() *redis.Script {
	return redis.NewScript(`
if redis.call('GET', KEYS[1]) == ARGV[1] then return redis.call('DEL', KEYS[1]) end
return 0
`)
}

// Unset implements state.Shared.
func (store *Store) Unset(ctx context.Context, key string, value []byte) humane.Error {
	if runErr := store.forgetValue.Run(ctx, store.client, []string{"aigw:value:" + key}, value).Err(); runErr != nil {
		return humane.Wrap(runErr, "A value could not be removed.", advice)
	}

	return nil
}

// Take implements state.Admin. A missing value is nil.
func (store *Store) Take(ctx context.Context, key string, remove bool) ([]byte, humane.Error) {
	command := store.client.Get
	if remove {
		command = store.client.GetDel
	}

	value, readErr := command(ctx, "aigw:value:"+key).Bytes()
	if errors.Is(readErr, redis.Nil) {
		return nil, nil
	}

	if readErr != nil {
		return nil, humane.Wrap(readErr, "A value could not be read.", advice)
	}

	return value, nil
}

// Count implements state.Counters.
func (store *Store) Count(ctx context.Context, name string, fields map[string]int64, example string, keep time.Duration) humane.Error {
	pipe, counter, examples := store.client.Pipeline(), "aigw:count:"+name, "aigw:examples:"+name

	for field, count := range fields {
		pipe.HIncrBy(ctx, counter, field, count)

		if example != "" {
			pipe.HSetNX(ctx, examples, exampleField(field, example), example)
		}
	}

	pipe.Expire(ctx, counter, keep)
	pipe.Expire(ctx, examples, keep)

	if _, pipeErr := pipe.Exec(ctx); pipeErr != nil {
		return humane.Wrap(pipeErr, "A counter could not be raised.", advice)
	}

	return nil
}

// exampleField spreads examples over a few places, and the first one in each
// place stays.
func exampleField(field, example string) string {
	return field + "\x00" + strconv.Itoa(int(example[len(example)-1])%maxExamples)
}

// Counted implements state.Counters.
func (store *Store) Counted(ctx context.Context, name string) (map[string]int64, map[string][]string, humane.Error) {
	counts, countErr := store.client.HGetAll(ctx, "aigw:count:"+name).Result()
	remembered, examplesErr := store.client.HGetAll(ctx, "aigw:examples:"+name).Result()

	if readErr := errors.Join(countErr, examplesErr); readErr != nil {
		return nil, nil, humane.Wrap(readErr, "A counter could not be read.", advice)
	}

	fields := make(map[string]int64, len(counts))

	for field, text := range counts {
		count, parseErr := strconv.ParseInt(text, 10, 64)
		if parseErr != nil {
			return nil, nil, humane.Wrap(parseErr, "A counter is damaged.", adviceBug)
		}

		fields[field] = count
	}

	examples := map[string][]string{}

	for key, example := range remembered {
		field, _, _ := strings.Cut(key, "\x00")
		examples[field] = append(examples[field], example)
	}

	return fields, examples, nil
}
