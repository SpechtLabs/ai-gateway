package postgres_test

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/spechtlabs/ai-gateway/pkg/id"
	"github.com/spechtlabs/ai-gateway/pkg/store/filter"
	"github.com/spechtlabs/ai-gateway/pkg/store/postgres"
	"github.com/spechtlabs/ai-gateway/pkg/store/postgres/postgrestest"
)

// The questions people ask most must be answered from an index, whatever the
// number of events. An empty table is always read as a whole, so the test
// forbids that and looks at which index Postgres takes then. The conditions
// come from the filter itself: a hand-written one can use an index that the
// real question misses. `mise run db:scale` asks the same with 50 million
// events.
func TestQuestionsHaveIndexes(t *testing.T) {
	t.Parallel()

	settings, password := postgrestest.Empty(t)

	database, openErr := postgres.Open(t.Context(), settings, password)
	if openErr != nil {
		t.Fatal(openErr.Display())
	}
	defer database.Close()

	if migrateErr := database.Migrate(t.Context()); migrateErr != nil {
		t.Fatal(migrateErr.Display())
	}

	if maintainErr := database.Maintain(t.Context(), time.Now(), 24*time.Hour); maintainErr != nil {
		t.Fatal(maintainErr.Display())
	}

	connection := postgrestest.Connect(t, settings)
	if _, setErr := connection.Exec(t.Context(), `SET enable_seqscan = off; SET enable_bitmapscan = off`); setErr != nil {
		t.Fatal(setErr)
	}

	cases := []struct {
		name  string
		query string
		index string
	}{
		{
			name:  "one request by its ID",
			query: `SELECT cursor FROM usage_events WHERE ` + compiled(t, `request == "`+id.New()+`"`),
			index: "_pkey",
		},
		{
			name:  "the newest requests of one person",
			query: `SELECT cursor FROM usage_events WHERE ` + compiled(t, `user == "eva"`) + ` AND started_at >= now() - interval '1 day' ORDER BY cursor DESC LIMIT 50`,
			index: "user_id_cursor_idx",
		},
		{
			name:  "the requests of one session",
			query: `SELECT cursor FROM usage_events WHERE ` + compiled(t, `session == "s"`) + ` AND user_id = 'eva' AND started_at >= now() - interval '1 day' ORDER BY started_at LIMIT 50`,
			index: "session_user_id_started_at_idx",
		},
		{
			name:  "the newest failures of one provider",
			query: `SELECT cursor FROM usage_events WHERE upstream = 'bedrock' AND status >= 400 ORDER BY cursor DESC LIMIT 50`,
			index: "upstream_cursor_idx",
		},
		{
			name:  "the days of one person",
			query: `SELECT sum(cost_micros) FROM usage_daily WHERE user_id = 'eva' AND day >= now() - interval '30 days'`,
			index: "user_id_day_idx",
		},
		{
			name:  "the sessions of one person",
			query: `SELECT id FROM sessions AS session WHERE session.user_id = 'eva' ORDER BY session.started_at DESC, session.user_id DESC, session.id DESC LIMIT 51`,
			index: "sessions_",
		},
		{
			name:  "the hours of one person",
			query: `SELECT sum(cost_micros) FROM usage_hourly WHERE user_id = 'eva' AND hour >= now() - interval '30 days'`,
			index: "usage_hourly_",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rows, queryErr := connection.Query(t.Context(), `EXPLAIN (COSTS OFF) `+tc.query)
			if queryErr != nil {
				t.Fatal(queryErr)
			}

			lines, collectErr := pgx.CollectRows(rows, pgx.RowTo[string])
			if collectErr != nil {
				t.Fatal(collectErr)
			}

			plan := strings.Join(lines, "\n")
			if strings.Contains(plan, "Seq Scan") || !strings.Contains(plan, tc.index) {
				t.Errorf("the plan reads the whole table, or not the index %q:\n%s", tc.index, plan)
			}
		})
	}
}

// compiled returns the condition the search makes of a filter, with its
// parameters written out, so that the plans here are the plans of the real
// questions.
func compiled(t *testing.T, text string) string {
	t.Helper()

	parsed, parseErr := filter.Parse(text)
	if parseErr != nil {
		t.Fatal(parseErr.Display())
	}

	condition, arguments, compileErr := parsed.SQL(filter.RequestColumns(""), nil)
	if compileErr != nil {
		t.Fatal(compileErr.Display())
	}

	for index := len(arguments); index > 0; index-- {
		written := fmt.Sprint(arguments[index-1])
		if at, isTime := arguments[index-1].(time.Time); isTime {
			written = at.Format(time.RFC3339Nano)
		}

		condition = strings.ReplaceAll(condition, "$"+strconv.Itoa(index), "'"+written+"'")
	}

	return condition
}
