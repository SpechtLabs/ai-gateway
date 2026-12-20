package postgres_test

import (
	"errors"
	"fmt"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/metering/cost"
	"github.com/spechtlabs/ai-gateway/pkg/state"
	"github.com/spechtlabs/ai-gateway/pkg/store"
	"github.com/spechtlabs/ai-gateway/pkg/store/postgres"
	"github.com/spechtlabs/ai-gateway/pkg/store/postgres/postgrestest"
)

// connect returns a migrated store and a separate connection to it.
func connect(t *testing.T) (*postgres.Database, *pgx.Conn) {
	t.Helper()

	settings, password := postgrestest.Empty(t)

	database, openErr := postgres.Open(t.Context(), settings, password)
	if openErr != nil {
		t.Fatal(openErr.Display())
	}

	t.Cleanup(database.Close)

	if migrateErr := database.Migrate(t.Context()); migrateErr != nil {
		t.Fatal(migrateErr.Display())
	}

	return database, postgrestest.Connect(t, settings)
}

// poll reads everything after the cursor.
func poll(t *testing.T, database *postgres.Database, cursor int64) ([]string, int64) {
	t.Helper()

	events, eventErr := database.Events(t.Context(), store.EventFilter{Cursor: cursor, Limit: 1000})
	if eventErr != nil {
		t.Fatal(eventErr.Display())
	}

	requests := make([]string, 0, len(events))

	for _, event := range events {
		if event.Cursor <= cursor {
			t.Errorf("cursor %d comes after %d", event.Cursor, cursor)
		}

		requests = append(requests, event.RequestID)
		cursor = event.Cursor
	}

	return requests, cursor
}

// An event that takes long to store must not be overtaken: a poller that
// has seen a higher cursor would never come back for it.
func TestPollerSeesLateCommit(t *testing.T) {
	t.Parallel()

	database, connection := connect(t)
	slow := charged(1, "slow", state.KindFinal, 1, 1, func(event *state.Event) { event.User = "entra:slow" })

	// A row lock holds the transaction of the first event open.
	blocker, beginErr := connection.Begin(t.Context())
	if beginErr != nil {
		t.Fatal(beginErr)
	}

	if _, lockErr := blocker.Exec(t.Context(), `INSERT INTO users (id, first_seen, last_seen) VALUES ('entra:slow', now(), now())`); lockErr != nil {
		t.Fatal(lockErr)
	}

	stored := make(chan humane.Error, 2)

	go func() { stored <- database.Ingest(t.Context(), []state.Charged{slow}) }()

	waiting := `SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'`
	for count := 0; count < 1; time.Sleep(10 * time.Millisecond) {
		if countErr := connection.QueryRow(t.Context(), waiting).Scan(&count); countErr != nil {
			t.Fatal(countErr)
		}
	}

	go func() {
		stored <- database.Ingest(t.Context(), []state.Charged{charged(2, "fast", state.KindFinal, 1, 1)})
	}()

	select {
	case storeErr := <-stored:
		t.Fatalf("an event was stored while an earlier one was not: %v", storeErr)
	case <-time.After(300 * time.Millisecond):
	}

	if early, _ := poll(t, database, 0); len(early) > 0 {
		t.Errorf("events were shown before the earlier one: %v", early)
	}

	if rollbackErr := blocker.Rollback(t.Context()); rollbackErr != nil {
		t.Fatal(rollbackErr)
	}

	for range 2 {
		if ingestErr := <-stored; ingestErr != nil {
			t.Fatal(ingestErr.Display())
		}
	}

	if requests, _ := poll(t, database, 0); !reflect.DeepEqual(requests, []string{named("slow"), named("fast")}) {
		t.Errorf("the poll = %v", requests)
	}
}

// A poller follows while workers store and number at the same time.
func TestPollerMissesNothing(t *testing.T) {
	t.Parallel()

	const workers, each = 6, 40

	database := postgrestest.New(t)

	var storing, numbering sync.WaitGroup

	done := make(chan struct{})

	for worker := range workers {
		storing.Go(func() {
			for index := range each {
				stream := worker*1000 + index + 1
				ingest(t, database, charged(stream, fmt.Sprintf("r%d", stream), state.KindFinal, 1, 1, func(event *state.Event) {
					event.User = fmt.Sprintf("entra:%d", worker)
					event.StartedAt = noon.Add(-time.Duration(stream) * time.Second)
				}))
			}
		})
	}

	for range 3 {
		numbering.Go(func() {
			for running := true; running; {
				select {
				case <-done:
					running = false
				default:
				}
			}
		})
	}

	seen := map[string]bool{}
	cursor := int64(0)

	follow := func() {
		var requests []string

		requests, cursor = poll(t, database, cursor)
		for _, request := range requests {
			seen[request] = true
		}
	}

	go func() { storing.Wait(); close(done) }()

	for running := true; running; {
		select {
		case <-done:
			running = false
		default:
		}

		follow()
	}

	numbering.Wait()
	follow()

	if len(seen) != workers*each || cursor != workers*each {
		t.Errorf("the poller saw %d events up to cursor %d, want %d", len(seen), cursor, workers*each)
	}
}

func TestCorrectionGetsNewCursor(t *testing.T) {
	t.Parallel()

	database := postgrestest.New(t)
	ingest(t, database, charged(1, "a", state.KindEstimated, 5, 5), charged(2, "b", state.KindFinal, 5, 5))

	_, cursor := poll(t, database, 0)

	ingest(t, database, charged(3, "a", state.KindFinal, 7, 2))

	if requests, _ := poll(t, database, cursor); !reflect.DeepEqual(requests, []string{named("a")}) {
		t.Errorf("after the correction = %v", requests)
	}
}

func TestRestore(t *testing.T) {
	t.Parallel()

	database := postgrestest.New(t, postgres.WithSessionBudgets([]string{"session"}))
	open := state.Charge{Budget: "session", Start: noon.Add(-time.Hour).Unix(), End: noon.Add(4 * time.Hour).Unix()}
	closed := state.Charge{Budget: "session", Start: noon.Add(-9 * time.Hour).Unix(), End: noon.Add(-4 * time.Hour).Unix()}
	entry := v1alpha1.AuditEntry{At: noon, Actor: "entra:1", Action: "test", Target: "entra:11"}

	first := charged(1, "a", state.KindFinal, 100, 100)
	first.Charges = []state.Charge{week, closed}
	second := charged(2, "b", state.KindFinal, 30, 30)
	second.Charges = []state.Charge{week, open}
	old := charged(3, "c", state.KindFinal, 9, 9, func(event *state.Event) { event.StartedAt = noon.AddDate(0, 0, -63) })
	old.Charges = nil
	ingest(t, database, first, second, old)

	grant := func(number int, user string, micros int64) store.Grant {
		return store.Grant{
			ID: grantID(number), User: user, Budget: "weekly", AmountMicros: micros, Reason: "x", CreatedBy: "entra:1",
			CreatedAt: noon, ExpiresAt: time.Unix(week.End, 0),
			WindowStart: time.Unix(week.Start, 0),
		}
	}

	expired := grant(4, "entra:11", 1000)
	expired.WindowStart, expired.ExpiresAt = noon.AddDate(0, 0, -9), noon.AddDate(0, 0, -2)

	for _, added := range []store.Grant{grant(1, "entra:11", 5), grant(2, "entra:11", 6), grant(3, "entra:99", 7), expired, grant(5, "entra:11", 50)} {
		if grantErr := database.AddGrant(t.Context(), added, entry); grantErr != nil {
			t.Fatal(grantErr.Display())
		}
	}

	if revokeErr := database.RevokeGrant(t.Context(), grantID(5), entry, func(store.Grant) humane.Error { return nil }); revokeErr != nil {
		t.Fatal(revokeErr.Display())
	}

	for _, user := range []string{"entra:5", "entra:6"} {
		if blockErr := database.Block(t.Context(), user, "left", entry); blockErr != nil {
			t.Fatal(blockErr.Display())
		}
	}

	if unblockErr := database.Unblock(t.Context(), "entra:6", entry); unblockErr != nil {
		t.Fatal(unblockErr.Display())
	}

	restored, restoreErr := database.Restore(t.Context(), noon, nil)
	if restoreErr != nil {
		t.Fatal(restoreErr.Display())
	}

	want := state.Restored{
		Spends: []state.Spend{
			{User: "entra:11", Charge: week, Spent: 130, Granted: 11},
			{User: "entra:99", Charge: week, Granted: 7},
			{User: "entra:11", Charge: open, Spent: 30, Session: true},
		},
		Blocked: map[string]string{"entra:5": "left"},
		Totals:  map[string]cost.Micros{"2026-12-16": 130},
	}
	if !reflect.DeepEqual(restored, want) {
		t.Errorf("restored = %+v, want %+v", restored, want)
	}
}

func TestRevokeGrant(t *testing.T) {
	t.Parallel()

	database := postgrestest.New(t)
	entry := v1alpha1.AuditEntry{At: noon, Actor: "entra:1", Action: "grant.delete"}
	grant := store.Grant{ID: grantID(1), User: "entra:11", Budget: "weekly", AmountMicros: 5, CreatedAt: noon, ExpiresAt: noon.Add(time.Hour), WindowStart: noon}

	if grantErr := database.AddGrant(t.Context(), grant, v1alpha1.AuditEntry{At: noon}); grantErr != nil {
		t.Fatal(grantErr.Display())
	}

	failing := func(store.Grant) humane.Error { return humane.New("Redis is away.", "Wait.") }
	if revokeErr := database.RevokeGrant(t.Context(), grantID(1), entry, failing); revokeErr == nil {
		t.Fatal("the failure was hidden")
	}

	if grants, listErr := database.Grants(t.Context()); listErr != nil || len(grants) != 1 {
		t.Fatalf("grants = %v, %v", grants, listErr)
	}

	// Two admins click at the same time.
	var (
		running         sync.WaitGroup
		mutex           sync.Mutex
		applied, missed int
	)

	for range 5 {
		running.Go(func() {
			revokeErr := database.RevokeGrant(t.Context(), grantID(1), entry, func(store.Grant) humane.Error {
				mutex.Lock()
				defer mutex.Unlock()

				applied++

				return nil
			})

			if _, isMissing := errors.AsType[*store.NotFoundError](revokeErr); isMissing {
				mutex.Lock()
				defer mutex.Unlock()

				missed++
			}
		})
	}

	running.Wait()

	if applied != 1 || missed != 4 {
		t.Errorf("applied %d times, %d missed", applied, missed)
	}

	// The person the grant was for has sent a request, so the log knows a name.
	ingest(t, database, charged(1, "named", state.KindFinal, 1, 1))

	list, auditErr := database.Audit(t.Context(), "")
	if auditErr != nil || len(list.Items) != 2 || list.Items[0].Target != "entra:11" || list.Items[0].Details["budget"] != "weekly" {
		t.Errorf("audit = %+v, %v", list, auditErr)
	}

	if entry := list.Items[0]; entry.TargetName != "Eva Example" || entry.ActorName != "" {
		t.Errorf("the entry names %q as target and %q as actor, want Eva Example and nobody", entry.TargetName, entry.ActorName)
	}
}

func TestMigrate(t *testing.T) {
	t.Parallel()

	settings, password := postgrestest.Empty(t)

	database, openErr := postgres.Open(t.Context(), settings, password)
	if openErr != nil {
		t.Fatal(openErr.Display())
	}
	defer database.Close()

	if currentErr := database.Current(t.Context()); currentErr == nil {
		t.Error("an empty database counts as current")
	}

	var running sync.WaitGroup

	for range 4 {
		running.Go(func() {
			if migrateErr := database.Migrate(t.Context()); migrateErr != nil {
				t.Error(migrateErr.Display())
			}
		})
	}

	running.Wait()

	if currentErr := database.Current(t.Context()); currentErr != nil {
		t.Error(currentErr.Display())
	}
}

func TestMaintain(t *testing.T) {
	t.Parallel()

	database, connection := connect(t)
	old := func(event *state.Event) { event.StartedAt, event.Session = noon.AddDate(0, 0, -40), "s-old" }
	ingest(t, database, charged(1, "old", state.KindFinal, 5, 5, old), charged(2, "new", state.KindFinal, 6, 6))

	for range 2 {
		if maintainErr := database.Maintain(t.Context(), noon, 30*24*time.Hour); maintainErr != nil {
			t.Fatal(maintainErr.Display())
		}
	}

	var partitions, sessions int
	if scanErr := connection.QueryRow(t.Context(), `
		SELECT (SELECT count(*) FROM pg_inherits WHERE inhparent = 'usage_events'::regclass), (SELECT count(*) FROM sessions)`).
		Scan(&partitions, &sessions); scanErr != nil {
		t.Fatal(scanErr)
	}

	if partitions != 8 || sessions != 1 {
		t.Errorf("%d partitions and %d sessions, want 8 and 1", partitions, sessions)
	}

	// The totals outlive the events.
	rows, summaryErr := database.Summary(t.Context(), store.SummaryFilter{GroupBy: []store.Dimension{store.DimensionDay}})
	if summaryErr != nil || len(rows) != 2 {
		t.Errorf("rows = %+v, %v", rows, summaryErr)
	}
}

func TestPricesAndDocuments(t *testing.T) {
	t.Parallel()

	database, connection := connect(t)
	price := func(input float64) []store.Price {
		return []store.Price{{Upstream: "bedrock", Model: "opus", Price: config.Price{Rates: config.Rates{Input: &input}}}}
	}

	for hour, input := range []float64{5, 5, 6, 5} {
		if saveErr := database.SavePrices(t.Context(), price(input), noon.Add(time.Duration(hour)*time.Hour)); saveErr != nil {
			t.Fatal(saveErr.Display())
		}
	}

	var prices, current int
	if scanErr := connection.QueryRow(t.Context(), `SELECT count(*), count(*) FILTER (WHERE valid_to IS NULL) FROM prices`).Scan(&prices, &current); scanErr != nil {
		t.Fatal(scanErr)
	}

	if prices != 3 || current != 1 {
		t.Errorf("%d prices, %d current, want 3 and 1", prices, current)
	}

	if missing, readErr := database.Document(t.Context(), "limits"); readErr != nil || missing.Version != "" {
		t.Errorf("missing document = %+v, %v", missing, readErr)
	}

	for _, version := range []string{"1", "2"} {
		if saveErr := database.SaveDocument(t.Context(), state.Document{Name: "limits", Version: version, Content: []byte{0, 1}}, noon); saveErr != nil {
			t.Fatal(saveErr.Display())
		}
	}

	if stored, readErr := database.Document(t.Context(), "limits"); readErr != nil || stored.Version != "2" || len(stored.Content) != 2 {
		t.Errorf("document = %+v, %v", stored, readErr)
	}
}

func TestUsers(t *testing.T) {
	t.Parallel()

	database := postgrestest.New(t)
	ingest(t, database, charged(1, "a", state.KindEstimated, 5, 5), charged(2, "b", state.KindFinal, 5, 5),
		charged(3, "c", state.KindEstimated, 5, 5, func(event *state.Event) { event.StartedAt = noon.AddDate(0, 0, -8) }))

	if blockErr := database.Block(t.Context(), "entra:11", "left", v1alpha1.AuditEntry{At: noon}); blockErr != nil {
		t.Fatal(blockErr.Display())
	}

	user, userErr := database.User(t.Context(), "entra:11", noon)
	if userErr != nil || !user.Blocked || user.BlockReason != "left" || user.EstimatedRequests != 1 {
		t.Errorf("user = %+v, %v", user, userErr)
	}

	_, missingErr := database.User(t.Context(), "entra:12", noon)
	if _, isMissing := errors.AsType[*store.NotFoundError](missingErr); !isMissing {
		t.Errorf("error = %v", missingErr)
	}

	strangers, strangerErr := database.Strangers(t.Context(), []string{"entra:11", "11", "EVA example", "nobody@example.com"})
	if strangerErr != nil || !reflect.DeepEqual(strangers, []string{"nobody@example.com"}) {
		t.Errorf("strangers = %v, %v", strangers, strangerErr)
	}
}
