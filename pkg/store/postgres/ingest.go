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

// row is a usage event with its place in the Redis stream, and the cursor
// it gets.
type row struct {
	state.Event
	streamMillis int64
	streamSeq    int64
	cursor       int64
}

// delivery is one entry of the Redis stream.
type delivery struct {
	state.Charged
	streamMillis int64
	streamSeq    int64
}

// place identifies a delivery, like the primary key of `ingested`.
type place struct {
	millis, sequence int64
	requestID        string
}

func (delivered delivery) place() place {
	return place{millis: delivered.streamMillis, sequence: delivered.streamSeq, requestID: delivered.Event.RequestID}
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
// the same moment. Each transaction first takes the row that holds the last
// cursor, so one stores after the other. That makes the order of the cursors
// the order in which events become visible: a program that reads the usage
// API page by page never sees number 7 before number 6 exists. A transaction
// takes a few milliseconds, which is far more than the gateway needs.
func (database *Database) Ingest(ctx context.Context, events []state.Charged) humane.Error {
	if len(events) == 0 {
		return nil
	}

	delivered, parseErr := deliveries(events)
	if parseErr != nil {
		return parseErr
	}

	if partitionErr := database.prepare(ctx, delivered); partitionErr != nil {
		return humane.Wrap(partitionErr, "The partitions for usage events could not be created.", "Check that the login owns the tables.", advice)
	}

	ingestErr := database.transact(ctx, func(transaction pgx.Tx) error { return save(ctx, transaction, delivered) })
	if ingestErr != nil {
		// A partition this replica counted on may be gone.
		database.partitions.Clear()

		return humane.Wrap(ingestErr, fmt.Sprintf("%d usage events could not be stored.", len(events)), "They stay in Redis and are tried again.", advice)
	}

	return nil
}

// deliveries are events as they are stored, in the order of the stream.
func deliveries(events []state.Charged) ([]delivery, humane.Error) {
	delivered := make([]delivery, len(events))

	for index, event := range events {
		millis, sequence, parseErr := parseStreamID(event.ID)
		if parseErr != nil {
			return nil, parseErr
		}

		delivered[index] = delivery{Charged: clean(event), streamMillis: millis, streamSeq: sequence}
	}

	slices.SortStableFunc(delivered, func(left, right delivery) int {
		return cmp.Or(cmp.Compare(left.streamMillis, right.streamMillis), cmp.Compare(left.streamSeq, right.streamSeq))
	})

	return delivered, nil
}

// prepare creates the partitions the events need. It remembers the ones it
// has seen, so that it asks Postgres only when a new day begins.
func (database *Database) prepare(ctx context.Context, delivered []delivery) error {
	started, streamed := make([]time.Time, len(delivered)), make([]time.Time, len(delivered))
	for index, event := range delivered {
		started[index], streamed[index] = event.Event.StartedAt, time.UnixMilli(event.streamMillis)
	}

	needed := []struct {
		series
		times []time.Time
	}{
		{series: eventSeries, times: started}, {series: hourlySeries, times: started},
		{series: dailySeries, times: started}, {series: ingestedSeries, times: streamed},
	}

	for _, split := range needed {
		unknown := make([]time.Time, 0, 1)

		for _, at := range split.times {
			if _, known := database.partitions.Load(split.name(split.period.start(at))); !known {
				unknown = append(unknown, at)
			}
		}

		if len(unknown) == 0 {
			continue
		}

		if ensureErr := database.ensure(ctx, split.series, unknown); ensureErr != nil {
			return ensureErr
		}

		for _, at := range unknown {
			database.partitions.Store(split.name(split.period.start(at)), true)
		}
	}

	return nil
}

// save stores the events that are new.
func save(ctx context.Context, transaction pgx.Tx, delivered []delivery) error {
	// Whoever holds this row is the only one who stores events.
	var last int64
	if lockErr := transaction.QueryRow(ctx, `SELECT last FROM cursors FOR UPDATE`).Scan(&last); lockErr != nil {
		return lockErr
	}

	fresh, claimErr := claim(ctx, transaction, delivered)
	if claimErr != nil || len(fresh) == 0 {
		return claimErr
	}

	// Budgets take the difference Redis charged. Everything else takes the
	// difference to what is stored here.
	if chargeErr := saveCharges(ctx, transaction, fresh); chargeErr != nil {
		return chargeErr
	}

	rows := newest(fresh)
	for index := range rows {
		rows[index].cursor = last + int64(index) + 1
	}

	if _, raiseErr := transaction.Exec(ctx, `UPDATE cursors SET last = $1`, last+int64(len(rows))); raiseErr != nil {
		return raiseErr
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

// claim returns the deliveries that weren't stored before.
func claim(ctx context.Context, transaction pgx.Tx, delivered []delivery) ([]delivery, error) {
	millis, sequences, requests := make([]int64, len(delivered)), make([]int64, len(delivered)), make([]string, len(delivered))
	for index, event := range delivered {
		millis[index], sequences[index], requests[index] = event.streamMillis, event.streamSeq, event.Event.RequestID
	}

	rows, queryErr := transaction.Query(ctx, `
		INSERT INTO ingested (stream_ms, stream_seq, request_id)
		SELECT stream_ms, stream_seq, request::uuid
		FROM unnest($1::bigint[], $2::bigint[], $3::text[]) AS delivered (stream_ms, stream_seq, request)
		ORDER BY 1, 2, 3
		ON CONFLICT DO NOTHING
		RETURNING stream_ms, stream_seq, request_id::text`, millis, sequences, requests)
	if queryErr != nil {
		return nil, queryErr
	}

	claimed, collectErr := pgx.CollectRows(rows, func(found pgx.CollectableRow) (place, error) {
		var stored place

		scanErr := found.Scan(&stored.millis, &stored.sequence, &stored.requestID)

		return stored, scanErr
	})
	if collectErr != nil {
		return nil, collectErr
	}

	left := map[place]bool{}
	for _, stored := range claimed {
		left[stored] = true
	}

	var fresh []delivery

	for _, event := range delivered {
		// The same event twice in one batch counts once.
		if stored := event.place(); left[stored] {
			delete(left, stored)

			fresh = append(fresh, event)
		}
	}

	return fresh, nil
}

func saveCharges(ctx context.Context, transaction pgx.Tx, fresh []delivery) error {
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
func newest(fresh []delivery) []row {
	best := map[key]row{}

	for _, event := range fresh {
		candidate := row{Event: event.Event, streamMillis: event.streamMillis, streamSeq: event.streamSeq}

		if other, exists := best[candidate.key()]; !exists || candidate.replaces(other) {
			best[candidate.key()] = candidate
		}
	}

	return slices.SortedFunc(maps.Values(best), func(left, right row) int {
		return cmp.Or(left.StartedAt.Compare(right.StartedAt), cmp.Compare(left.RequestID, right.RequestID))
	})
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

// saveUsers keeps the name and the groups of the last request. Someone who
// only signed in so far has no last request, and their first one counts.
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
				name       = CASE WHEN (users.last_seen IS NULL OR excluded.last_seen >= users.last_seen) AND excluded.name <> '' THEN excluded.name ELSE users.name END,
				groups     = CASE WHEN users.last_seen IS NULL OR excluded.last_seen >= users.last_seen THEN excluded.groups ELSE users.groups END,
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
	var (
		old   row
		tried []byte
	)

	scanErr := transaction.QueryRow(ctx, `
		SELECT started_at, request_id::text, stream_ms, stream_seq, kind, user_id, groups, client, session, model, upstream,
		       status, error, attempts, first_byte_ms, duration_ms, input_tokens, output_tokens, cache_read_tokens,
		       cache_write_tokens, cache_write_1h_tokens, cost_micros, side, tried
		FROM usage_events WHERE request_id = $1 AND started_at = $2 FOR UPDATE`, wanted.requestID, time.UnixMicro(wanted.startedAt)).
		Scan(&old.StartedAt, &old.RequestID, &old.streamMillis, &old.streamSeq, &old.Kind, &old.User, &old.Groups, &old.Client, &old.Session,
			&old.Model, &old.Upstream, &old.Status, &old.Error, &old.Attempts, &old.FirstByteMillis, &old.DurationMillis, &old.Usage.Input,
			&old.Usage.Output, &old.Usage.CacheRead, &old.Usage.CacheWrite, &old.Usage.CacheWrite1h, &old.Cost, &old.Side, &tried)
	if scanErr != nil {
		return old, scanErr
	}

	return old, json.Unmarshal(tried, &old.Tried)
}

const insertEvent = `
	INSERT INTO usage_events (
		started_at, request_id, cursor, stream_ms, stream_seq, user_id, user_name, groups, client, client_version,
		session, agent, endpoint, requested_model, model, upstream, model_id, upstream_request_id,
		retention, proof, status, error, attempts, searches, first_byte_ms, duration_ms,
		input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, cache_write_1h_tokens,
		web_searches, cost_micros, kind, findings, side, tried, tried_upstreams, tags, agent_name, agent_parent, decision)
	VALUES (
		@started_at, @request_id, @cursor, @stream_ms, @stream_seq, @user_id, @user_name, @groups, @client, @client_version,
		@session, @agent, @endpoint, @requested_model, @model, @upstream, @model_id, @upstream_request_id,
		@retention, @proof, @status, @error, @attempts, @searches, @first_byte_ms, @duration_ms,
		@input_tokens, @output_tokens, @cache_read_tokens, @cache_write_tokens, @cache_write_1h_tokens,
		@web_searches, @cost_micros, @kind, @findings, @side, @tried, @tried_upstreams, @tags, @agent_name, @agent_parent, @decision)
	ON CONFLICT (request_id, started_at) DO NOTHING`

// updateEvent gives the event a new cursor, so that pollers get it again.
const updateEvent = `
	UPDATE usage_events SET
		cursor = @cursor, stream_ms = @stream_ms, stream_seq = @stream_seq, user_id = @user_id, user_name = @user_name,
		groups = @groups, client = @client, client_version = @client_version, session = @session, agent = @agent,
		endpoint = @endpoint, requested_model = @requested_model, model = @model, upstream = @upstream,
		model_id = @model_id, upstream_request_id = @upstream_request_id, retention = @retention, proof = @proof,
		status = @status, error = @error, attempts = @attempts, searches = @searches,
		first_byte_ms = @first_byte_ms, duration_ms = @duration_ms, input_tokens = @input_tokens,
		output_tokens = @output_tokens, cache_read_tokens = @cache_read_tokens,
		cache_write_tokens = @cache_write_tokens, cache_write_1h_tokens = @cache_write_1h_tokens,
		web_searches = @web_searches, cost_micros = @cost_micros, kind = @kind, findings = @findings,
		side = @side, tried = @tried, tried_upstreams = @tried_upstreams, tags = @tags,
		agent_name = @agent_name, agent_parent = @agent_parent, decision = coalesce(@decision, decision)
	WHERE request_id = @request_id AND started_at = @started_at`

func eventArguments(event row) (pgx.NamedArgs, error) {
	findings, encodeErr := json.Marshal(event.Findings)
	if encodeErr != nil {
		return nil, encodeErr
	}

	tried, encodeErr := json.Marshal(event.Tried)
	if encodeErr != nil {
		return nil, encodeErr
	}

	// An estimate for a request whose replica died knows no trace. Nil
	// keeps the column empty.
	var decision *string

	if event.Trace != nil {
		encoded, traceErr := json.Marshal(event.Trace)
		if traceErr != nil {
			return nil, traceErr
		}

		text := string(encoded)
		decision = &text
	}

	return pgx.NamedArgs{
		"decision": decision,
		"side":     string(event.Side), "tried": string(tried), "tried_upstreams": triedUpstreams(event.Tried), "tags": event.Tags,
		"started_at": event.StartedAt, "request_id": event.RequestID, "cursor": event.cursor,
		"stream_ms": event.streamMillis, "stream_seq": event.streamSeq,
		userColumn: event.User, "user_name": event.UserName, "groups": event.Groups,
		clientColumn: event.Client, "client_version": event.ClientVersion,
		"session": event.Session, "agent": event.Agent, "agent_name": event.AgentName, "agent_parent": event.AgentParent, "endpoint": event.Endpoint,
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

// triedUpstreams lists the providers that were called, each once, for the
// filter.
func triedUpstreams(tried []state.Attempt) []string {
	upstreams := make([]string, 0, len(tried))
	for _, attempt := range tried {
		if !slices.Contains(upstreams, attempt.Upstream) {
			upstreams = append(upstreams, attempt.Upstream)
		}
	}

	return upstreams
}

// clean makes texts storable: Postgres refuses zero bytes, and keeps times
// in microseconds.
func clean(charged state.Charged) state.Charged {
	event := &charged.Event
	event.StartedAt = event.StartedAt.UTC().Truncate(time.Microsecond)
	event.RequestID = storedID(event.RequestID, event.StartedAt)

	for _, field := range []*string{
		&event.User, &event.UserName, &event.Client, &event.ClientVersion, &event.Session, &event.Agent, &event.AgentName, &event.AgentParent,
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
	event.Side = state.Side(cleanText(string(event.Side)))

	// Never nil, so that it is stored as a list.
	tried := make([]state.Attempt, 0, min(len(event.Tried), state.MaxTried))
	for _, attempt := range event.Tried[:cap(tried)] {
		attempt.Upstream, attempt.Kind = cleanText(attempt.Upstream), state.FailureKind(cleanText(string(attempt.Kind)))
		tried = append(tried, attempt)
	}

	event.Tried = tried

	// Never nil either. The replicas check the tags; this bounds what a
	// stream that somebody else wrote to can put into the table.
	tags := make([]string, 0, min(len(event.Tags), state.MaxTags))
	for _, tag := range event.Tags[:cap(tags)] {
		tags = append(tags, cleanText(tag))
	}

	event.Tags = tags

	return charged
}

func cleanText(text string) string {
	text = strings.ReplaceAll(strings.ToValidUTF8(text, "�"), "\x00", "")
	if len(text) > maxText {
		text = strings.ToValidUTF8(text[:maxText], "")
	}

	return text
}
