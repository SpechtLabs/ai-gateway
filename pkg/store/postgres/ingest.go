package postgres

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/guard/retention"
	"github.com/spechtlabs/ai-gateway/pkg/metering/cost"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// maxText bounds names that clients send. Indexes can't hold long texts, and
// one event that can't be stored would hold up all others.
const maxText = 512

// row is a usage event with its place in the Redis stream.
type row struct {
	state.Event
	streamMillis int64
	streamSeq    int64
}

// key identifies a request, like the primary key of the table.
type key struct {
	startedAt int64
	requestID string
}

func (stored row) key() key {
	return key{startedAt: stored.StartedAt.UnixMicro(), requestID: stored.RequestID}
}

// replaces reports whether this event corrects the other one. An estimate
// never replaces a real cost. Otherwise the later event wins, because
// workers can store them in any order.
func (stored row) replaces(other row) bool {
	estimated, otherEstimated := stored.Kind == state.KindEstimated, other.Kind == state.KindEstimated
	if estimated != otherEstimated {
		return otherEstimated
	}

	return cmp.Or(cmp.Compare(stored.streamMillis, other.streamMillis), cmp.Compare(stored.streamSeq, other.streamSeq)) > 0
}

// Ingest implements store.Worker.
//
// Two workers can store the same events, or two events of one request, at
// the same moment. Every step therefore first claims its row: the insert of
// the second worker waits until the first has committed, and then finds the
// row. All steps touch rows in sorted order, so workers rarely deadlock, and
// transact repeats the transaction if they do.
func (database *Database) Ingest(ctx context.Context, events []state.Charged) humane.Error {
	if len(events) == 0 {
		return nil
	}

	charged := make([]state.Charged, len(events))
	days := make([]time.Time, len(events))

	for index, event := range events {
		charged[index] = clean(event)
		days[index] = dayOf(charged[index].Event.StartedAt)
	}

	slices.SortStableFunc(charged, func(left, right state.Charged) int { return cmp.Compare(left.ID, right.ID) })

	if partitionErr := database.ensurePartitions(ctx, days); partitionErr != nil {
		return humane.Wrap(partitionErr, "The partitions for usage events could not be created.", "Check that the login owns the tables.", advice)
	}

	ingestErr := database.transact(ctx, func(transaction pgx.Tx) error { return save(ctx, transaction, charged) })
	if ingestErr != nil {
		return humane.Wrap(ingestErr, fmt.Sprintf("%d usage events could not be stored.", len(events)), "They stay in Redis and are tried again.", advice)
	}

	return nil
}

// save stores the events that are new.
func save(ctx context.Context, transaction pgx.Tx, charged []state.Charged) error {
	fresh, claimErr := claim(ctx, transaction, charged)
	if claimErr != nil || len(fresh) == 0 {
		return claimErr
	}

	// Budgets take the difference Redis charged. Everything else takes the
	// difference to what is stored here.
	if chargeErr := saveCharges(ctx, transaction, fresh); chargeErr != nil {
		return chargeErr
	}

	rows, parseErr := newest(fresh)
	if parseErr != nil {
		return parseErr
	}

	if userErr := saveUsers(ctx, transaction, rows); userErr != nil {
		return userErr
	}

	changes, eventErr := saveEvents(ctx, transaction, rows)
	if eventErr != nil {
		return eventErr
	}

	return saveTotals(ctx, transaction, changes)
}

// claim returns the events that weren't stored before.
func claim(ctx context.Context, transaction pgx.Tx, charged []state.Charged) ([]state.Charged, error) {
	streams, requests := make([]string, len(charged)), make([]string, len(charged))
	for index, event := range charged {
		streams[index], requests[index] = event.ID, event.Event.RequestID
	}

	rows, queryErr := transaction.Query(ctx, `
		INSERT INTO ingested (stream_id, request_id)
		SELECT * FROM unnest($1::text[], $2::text[]) ORDER BY 1, 2
		ON CONFLICT DO NOTHING
		RETURNING stream_id, request_id`, streams, requests)
	if queryErr != nil {
		return nil, queryErr
	}

	claimed, collectErr := pgx.CollectRows(rows, func(found pgx.CollectableRow) ([2]string, error) {
		var pair [2]string

		scanErr := found.Scan(&pair[0], &pair[1])

		return pair, scanErr
	})
	if collectErr != nil {
		return nil, collectErr
	}

	left := map[[2]string]bool{}
	for _, pair := range claimed {
		left[pair] = true
	}

	var fresh []state.Charged

	for _, event := range charged {
		// The same event twice in one batch counts once.
		if pair := [2]string{event.ID, event.Event.RequestID}; left[pair] {
			delete(left, pair)

			fresh = append(fresh, event)
		}
	}

	return fresh, nil
}

func saveCharges(ctx context.Context, transaction pgx.Tx, fresh []state.Charged) error {
	type window struct {
		user   string
		charge state.Charge
	}

	spent := map[window]cost.Micros{}

	for _, event := range fresh {
		for _, charge := range event.Charges {
			spent[window{user: event.Event.User, charge: charge}] += event.Difference
		}
	}

	windows := slices.SortedFunc(maps.Keys(spent), func(left, right window) int {
		return cmp.Or(cmp.Compare(left.user, right.user), cmp.Compare(left.charge.Budget, right.charge.Budget),
			cmp.Compare(left.charge.Start, right.charge.Start), cmp.Compare(left.charge.End, right.charge.End))
	})

	batch := &pgx.Batch{}
	for _, charged := range windows {
		batch.Queue(`
			INSERT INTO budget_charges (user_id, budget, window_start, window_end, spent_micros)
			VALUES ($1, $2, to_timestamp($3), to_timestamp($4), $5)
			ON CONFLICT (user_id, budget, window_start, window_end)
			DO UPDATE SET spent_micros = budget_charges.spent_micros + excluded.spent_micros`,
			charged.user, charged.charge.Budget, charged.charge.Start, charged.charge.End, int64(spent[charged]))
	}

	return transaction.SendBatch(ctx, batch).Close()
}

// newest returns one event per request, sorted.
func newest(fresh []state.Charged) ([]row, humane.Error) {
	best := map[key]row{}

	for _, event := range fresh {
		millis, sequence, parseErr := parseStreamID(event.ID)
		if parseErr != nil {
			return nil, parseErr
		}

		candidate := row{Event: event.Event, streamMillis: millis, streamSeq: sequence}

		if other, exists := best[candidate.key()]; !exists || candidate.replaces(other) {
			best[candidate.key()] = candidate
		}
	}

	return slices.SortedFunc(maps.Values(best), func(left, right row) int {
		return cmp.Or(left.StartedAt.Compare(right.StartedAt), cmp.Compare(left.RequestID, right.RequestID))
	}), nil
}

// parseStreamID reads an ID of Redis, such as `1765990000000-3`.
func parseStreamID(text string) (int64, int64, humane.Error) {
	millis, sequence, _ := strings.Cut(text, "-")
	first, firstErr := strconv.ParseInt(millis, 10, 64)
	second, secondErr := strconv.ParseInt(cmp.Or(sequence, "0"), 10, 64)

	if parseErr := cmp.Or(firstErr, secondErr); parseErr != nil {
		return 0, 0, humane.Wrap(parseErr, fmt.Sprintf("The event ID %q isn't one of Redis.", text), "Pass events on as Redis returned them.")
	}

	return first, second, nil
}

// saveUsers keeps the name and the groups of the last request.
func saveUsers(ctx context.Context, transaction pgx.Tx, rows []row) error {
	type span struct{ first, last row }

	seen := map[string]span{}

	for _, event := range rows { // Sorted by time.
		known, exists := seen[event.User]
		if !exists {
			known.first = event
		}

		known.last = event
		seen[event.User] = known
	}

	batch := &pgx.Batch{}

	for _, user := range slices.Sorted(maps.Keys(seen)) {
		batch.Queue(`
			INSERT INTO users (id, name, groups, first_seen, last_seen)
			VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (id) DO UPDATE SET
				name       = CASE WHEN excluded.last_seen >= users.last_seen AND excluded.name <> '' THEN excluded.name ELSE users.name END,
				groups     = CASE WHEN excluded.last_seen >= users.last_seen THEN excluded.groups ELSE users.groups END,
				first_seen = least(users.first_seen, excluded.first_seen),
				last_seen  = greatest(users.last_seen, excluded.last_seen)`,
			user, seen[user].last.UserName, seen[user].last.Groups, seen[user].first.StartedAt, seen[user].last.StartedAt)
	}

	return transaction.SendBatch(ctx, batch).Close()
}

// change is what an event replaced. The old row is empty for a new request.
type change struct {
	old, current row
	corrected    bool
}

// saveEvents inserts new requests and corrects known ones.
func saveEvents(ctx context.Context, transaction pgx.Tx, rows []row) ([]change, error) {
	inserted := make([]bool, len(rows))
	batch := &pgx.Batch{}

	for index, event := range rows {
		arguments, encodeErr := eventArguments(event)
		if encodeErr != nil {
			return nil, encodeErr
		}

		batch.Queue(insertEvent, arguments).Exec(func(tag pgconn.CommandTag) error {
			inserted[index] = tag.RowsAffected() == 1

			return nil
		})
	}

	if insertErr := transaction.SendBatch(ctx, batch).Close(); insertErr != nil {
		return nil, insertErr
	}

	var changes []change

	for index, event := range rows {
		if inserted[index] {
			changes = append(changes, change{current: event})

			continue
		}

		old, readErr := lockEvent(ctx, transaction, event.key())
		if readErr != nil {
			return nil, readErr
		}

		if !event.replaces(old) {
			continue
		}

		arguments, encodeErr := eventArguments(event)
		if encodeErr != nil {
			return nil, encodeErr
		}

		if _, updateErr := transaction.Exec(ctx, updateEvent, arguments); updateErr != nil {
			return nil, updateErr
		}

		changes = append(changes, change{old: old, current: event, corrected: true})
	}

	return changes, nil
}

// lockEvent reads what totals need of a stored event, and keeps other
// workers from changing it.
func lockEvent(ctx context.Context, transaction pgx.Tx, wanted key) (row, error) {
	var old row

	scanErr := transaction.QueryRow(ctx, `
		SELECT started_at, request_id, stream_ms, stream_seq, kind, user_id, groups, client, session, model, upstream,
		       status, duration_ms, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens,
		       cache_write_1h_tokens, cost_micros
		FROM usage_events WHERE started_at = $1 AND request_id = $2 FOR UPDATE`, time.UnixMicro(wanted.startedAt), wanted.requestID).
		Scan(&old.StartedAt, &old.RequestID, &old.streamMillis, &old.streamSeq, &old.Kind, &old.User, &old.Groups, &old.Client, &old.Session,
			&old.Model, &old.Upstream, &old.Status, &old.DurationMillis, &old.Usage.Input, &old.Usage.Output, &old.Usage.CacheRead,
			&old.Usage.CacheWrite, &old.Usage.CacheWrite1h, &old.Cost)

	return old, scanErr
}

const insertEvent = `
	INSERT INTO usage_events (
		started_at, request_id, stream_ms, stream_seq, user_id, user_name, groups, client, client_version,
		session, agent, endpoint, requested_model, model, upstream, model_id, upstream_request_id,
		retention, proof, status, error, attempts, searches, first_byte_ms, duration_ms,
		input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, cache_write_1h_tokens,
		web_searches, cost_micros, kind, findings)
	VALUES (
		@started_at, @request_id, @stream_ms, @stream_seq, @user_id, @user_name, @groups, @client, @client_version,
		@session, @agent, @endpoint, @requested_model, @model, @upstream, @model_id, @upstream_request_id,
		@retention, @proof, @status, @error, @attempts, @searches, @first_byte_ms, @duration_ms,
		@input_tokens, @output_tokens, @cache_read_tokens, @cache_write_tokens, @cache_write_1h_tokens,
		@web_searches, @cost_micros, @kind, @findings)
	ON CONFLICT (started_at, request_id) DO NOTHING`

// updateEvent removes the cursor, so that pollers get the event again.
const updateEvent = `
	UPDATE usage_events SET
		cursor = NULL, stream_ms = @stream_ms, stream_seq = @stream_seq, user_id = @user_id, user_name = @user_name,
		groups = @groups, client = @client, client_version = @client_version, session = @session, agent = @agent,
		endpoint = @endpoint, requested_model = @requested_model, model = @model, upstream = @upstream,
		model_id = @model_id, upstream_request_id = @upstream_request_id, retention = @retention, proof = @proof,
		status = @status, error = @error, attempts = @attempts, searches = @searches,
		first_byte_ms = @first_byte_ms, duration_ms = @duration_ms, input_tokens = @input_tokens,
		output_tokens = @output_tokens, cache_read_tokens = @cache_read_tokens,
		cache_write_tokens = @cache_write_tokens, cache_write_1h_tokens = @cache_write_1h_tokens,
		web_searches = @web_searches, cost_micros = @cost_micros, kind = @kind, findings = @findings
	WHERE started_at = @started_at AND request_id = @request_id`

func eventArguments(event row) (pgx.NamedArgs, error) {
	findings, encodeErr := json.Marshal(event.Findings)
	if encodeErr != nil {
		return nil, encodeErr
	}

	return pgx.NamedArgs{
		"started_at": event.StartedAt, "request_id": event.RequestID,
		"stream_ms": event.streamMillis, "stream_seq": event.streamSeq,
		userColumn: event.User, "user_name": event.UserName, "groups": event.Groups,
		clientColumn: event.Client, "client_version": event.ClientVersion,
		"session": event.Session, "agent": event.Agent, "endpoint": event.Endpoint,
		"requested_model": event.RequestedModel, "model": event.Model,
		"upstream": event.Upstream, "model_id": event.ModelID, "upstream_request_id": event.UpstreamRequestID,
		"retention": string(event.Retention), "proof": event.Proof,
		"status": event.Status, "error": event.Error, "attempts": event.Attempts, "searches": event.Searches,
		"first_byte_ms": event.FirstByteMillis, "duration_ms": event.DurationMillis,
		"input_tokens": event.Usage.Input, "output_tokens": event.Usage.Output,
		"cache_read_tokens": event.Usage.CacheRead, "cache_write_tokens": event.Usage.CacheWrite,
		"cache_write_1h_tokens": event.Usage.CacheWrite1h, "web_searches": event.Usage.WebSearches,
		"cost_micros": int64(event.Cost), "kind": string(event.Kind), "findings": string(findings),
	}, nil
}

// clean makes texts storable: Postgres refuses zero bytes, and keeps times
// in microseconds.
func clean(charged state.Charged) state.Charged {
	event := &charged.Event
	event.StartedAt = event.StartedAt.UTC().Truncate(time.Microsecond)

	for _, field := range []*string{
		&event.RequestID, &event.User, &event.UserName, &event.Client, &event.ClientVersion, &event.Session, &event.Agent,
		&event.Endpoint, &event.RequestedModel, &event.Model, &event.Upstream, &event.ModelID, &event.UpstreamRequestID, &event.Proof, &event.Error,
	} {
		*field = cleanText(*field)
	}

	event.Retention = retention.Level(cleanText(string(event.Retention)))

	groups := make([]string, len(event.Groups))
	for index, group := range event.Groups {
		groups[index] = cleanText(group)
	}

	slices.Sort(groups)
	event.Groups = slices.Compact(groups)

	findings := make([]state.Finding, len(event.Findings))
	for index, finding := range event.Findings {
		findings[index] = state.Finding{
			Decision: cleanText(finding.Decision), Reason: cleanText(finding.Reason),
			Rule: cleanText(finding.Rule), Detector: cleanText(finding.Detector),
		}
	}

	event.Findings = findings

	return charged
}

func cleanText(text string) string {
	text = strings.ReplaceAll(strings.ToValidUTF8(text, "�"), "\x00", "")
	if len(text) > maxText {
		text = strings.ToValidUTF8(text[:maxText], "")
	}

	return text
}
