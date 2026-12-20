//go:build scale

package postgres_test

import (
	"cmp"
	"context"
	"fmt"
	"net"
	"os"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/store"
	"github.com/spechtlabs/ai-gateway/pkg/store/filter"
	"github.com/spechtlabs/ai-gateway/pkg/store/postgres"
)

// Run with `mise run db:scale`, against a database that `mise run db:scale:load`
// filled. It asks what the web UI asks, and prints how long each answer took.

// The people of the generated data, from the busiest to a quiet one.
const (
	scaleBusy    = "https://idp.example.com:user0"
	scaleRegular = "https://idp.example.com:user50"
	scaleQuiet   = "https://idp.example.com:user4800"
)

// scaleBudget is what an answer may take before the test fails.
const scaleBudget = 2 * time.Second

func scaleDatabase(t *testing.T) (*postgres.Database, *pgx.Conn) {
	t.Helper()

	dsn := cmp.Or(os.Getenv("AIGW_SCALE_POSTGRES"), "postgres://postgres:test@localhost:5439/aigw?sslmode=disable")

	parsed, parseErr := pgx.ParseConfig(dsn)
	if parseErr != nil {
		t.Fatal(parseErr)
	}

	connection, connectErr := pgx.ConnectConfig(t.Context(), parsed)
	if connectErr != nil {
		t.Skipf("no database to measure, fill one with `mise run db:scale:load`: %v", connectErr)
	}

	t.Cleanup(func() { _ = connection.Close(context.WithoutCancel(t.Context())) })

	database, openErr := postgres.Open(t.Context(), postgres.Settings{
		Address: net.JoinHostPort(parsed.Host, strconv.Itoa(int(parsed.Port))), Database: parsed.Database, Username: parsed.User, TLS: "disable",
	}, postgres.WithPassword(func(context.Context) (string, humane.Error) { return parsed.Password, nil }))
	if openErr != nil {
		t.Fatal(openErr.Display())
	}

	t.Cleanup(database.Close)

	return database, connection
}

func scaleFilter(t *testing.T, text string) filter.Filter {
	t.Helper()

	parsed, parseErr := filter.Parse(text)
	if parseErr != nil {
		t.Fatal(parseErr.Display())
	}

	return parsed
}

func TestScale(t *testing.T) {
	database, connection := scaleDatabase(t)

	var (
		events    int64
		size      string
		requestID string
		session   string
	)

	if scanErr := connection.QueryRow(t.Context(), `
		SELECT (SELECT sum(reltuples)::bigint FROM pg_inherits JOIN pg_class ON oid = inhrelid WHERE inhparent = 'usage_events'::regclass),
		       pg_size_pretty(pg_database_size(current_database()))`).Scan(&events, &size); scanErr != nil {
		t.Fatal(scanErr)
	}

	if scanErr := connection.QueryRow(t.Context(), `
		SELECT request_id::text, session FROM usage_events
		WHERE user_id = $1 AND started_at BETWEEN now() - interval '40 days' AND now() - interval '39 days' LIMIT 1`, scaleRegular).
		Scan(&requestID, &session); scanErr != nil {
		t.Fatal(scanErr)
	}

	t.Logf("%d usage events, database of %s", events, size)

	today := time.Now().UTC().Truncate(24 * time.Hour).Add(24 * time.Hour)
	days := func(count int) store.Scope { return store.Scope{From: today.AddDate(0, 0, -count), To: today} }
	mine := func(user string, count int) store.Scope {
		scope := days(count)
		scope.User = user

		return scope
	}
	filtered := func(text string, count int) store.Scope {
		scope := days(count)
		scope.Filter = scaleFilter(t, text)

		return scope
	}
	summary := func(scope store.Scope, by ...store.Dimension) func(ctx context.Context) (int, humane.Error) {
		return func(ctx context.Context) (int, humane.Error) {
			rows, summaryErr := database.Summary(ctx, store.SummaryFilter{Scope: scope, GroupBy: by})

			return len(rows), summaryErr
		}
	}
	list := func(asked store.EventFilter) func(ctx context.Context) (int, humane.Error) {
		return func(ctx context.Context) (int, humane.Error) {
			asked.Descending, asked.Limit = true, 50
			rows, eventErr := database.Events(ctx, asked)

			return len(rows), eventErr
		}
	}
	sessions := func(asked store.SessionFilter) func(ctx context.Context) (int, humane.Error) {
		return func(ctx context.Context) (int, humane.Error) {
			found, sessionErr := database.Sessions(ctx, asked)

			return len(found.Items), sessionErr
		}
	}

	day, model, user, group := store.DimensionDay, store.DimensionModel, store.DimensionUser, store.DimensionGroup

	cases := []struct {
		name string
		ask  func(ctx context.Context) (int, humane.Error)
	}{
		{name: "overview: my 30 days by day and model", ask: summary(mine(scaleRegular, 30), day, model)},
		{name: "overview: the busiest person's 90 days", ask: summary(mine(scaleBusy, 90), day, model)},
		{name: "spending: everyone, 30 days by day and model", ask: summary(days(30), day, model)},
		{name: "spending: everyone, 90 days by day and model", ask: summary(days(90), day, model)},
		{name: "spending: everyone, 30 days by person", ask: summary(days(30), user)},
		{name: "spending: everyone, 90 days by person", ask: summary(days(90), user)},
		{name: "spending: everyone, 30 days by group", ask: summary(days(30), group)},
		{name: "spending: the flow of 30 days", ask: summary(days(30), store.DimensionClient, model, store.DimensionUpstream)},
		{name: "spending: one group, 30 days by day", ask: summary(filtered(`"team-7" in groups`, 30), day)},
		{name: "spending: one model, 30 days by person", ask: summary(filtered(`model == "grok-5"`, 30), user)},
		{name: "providers: 7 days by hour and provider", ask: summary(days(7), store.DimensionHour, store.DimensionUpstream)},
		{name: "requests: my newest", ask: list(store.EventFilter{Scope: store.Scope{User: scaleRegular}})},
		{name: "requests: a quiet person's newest", ask: list(store.EventFilter{Scope: store.Scope{User: scaleQuiet}})},
		{name: "requests: everyone's newest", ask: list(store.EventFilter{})},
		{name: "requests: one by its ID", ask: list(store.EventFilter{Scope: store.Scope{Filter: scaleFilter(t, fmt.Sprintf(`request == %q`, requestID))}})},
		{name: "requests: the newest failures", ask: list(store.EventFilter{Scope: store.Scope{Filter: scaleFilter(t, `status >= 500`)}})},
		{name: "requests: the newest failures of one provider", ask: list(store.EventFilter{Scope: store.Scope{Filter: scaleFilter(t, `status >= 400 && upstream == "oracle"`)}})},
		{name: "requests: the newest of a rare model", ask: list(store.EventFilter{Scope: store.Scope{Filter: scaleFilter(t, `model == "o5-mini"`)}})},
		{name: "requests: something nobody did", ask: list(store.EventFilter{Scope: filtered(`model == "nothing"`, 7)})},
		{name: "sessions: my newest", ask: sessions(store.SessionFilter{Scope: store.Scope{User: scaleRegular}})},
		{name: "sessions: everyone's newest", ask: sessions(store.SessionFilter{})},
		{name: "sessions: the most expensive of 30 days", ask: sessions(store.SessionFilter{Scope: days(30), ByCost: true})},
		{name: "sessions: one", ask: func(ctx context.Context) (int, humane.Error) {
			detail, sessionErr := database.Session(ctx, scaleRegular, session)

			return len(detail.Events), sessionErr
		}},
		{name: "people: the first page", ask: func(ctx context.Context) (int, humane.Error) {
			found, userErr := database.Users(ctx, store.UserFilter{Now: time.Now()})

			return len(found.Items), userErr
		}},
		{name: "people: a search", ask: func(ctx context.Context) (int, humane.Error) {
			found, userErr := database.Users(ctx, store.UserFilter{Text: "person 12", Now: time.Now()})

			return len(found.Items), userErr
		}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			took := make([]time.Duration, 0, 3)

			var rows int

			for range 3 {
				ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
				started := time.Now()

				found, askErr := tc.ask(ctx)

				cancel()

				if askErr != nil {
					t.Fatal(askErr.Display())
				}

				took, rows = append(took, time.Since(started)), found
			}

			slices.Sort(took)
			t.Logf("%8s first, %8s after, %5d rows", took[2].Round(100*time.Microsecond), took[0].Round(100*time.Microsecond), rows)

			if took[0] > scaleBudget {
				t.Errorf("the answer took %s, more than %s", took[0], scaleBudget)
			}
		})
	}
}
