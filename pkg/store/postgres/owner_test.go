package postgres_test

import (
	"context"
	"crypto/rand"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/state"
	"github.com/spechtlabs/ai-gateway/pkg/store/postgres"
	"github.com/spechtlabs/ai-gateway/pkg/store/postgres/postgrestest"
)

// In Google Cloud, `migrate`, `worker` and `admin` each have a login of their
// own, and none of them is a superuser.
func TestSeveralLoginsShareTheTables(t *testing.T) {
	t.Parallel()

	settings, _ := postgrestest.Empty(t)
	suffix := strings.ToLower(rand.Text())
	migrator, worker, admin := "migrate@"+suffix, "worker@"+suffix, "admin@"+suffix
	settings.Owner, settings.Members = "owner_"+suffix, []string{worker, admin}

	server := postgrestest.Connect(t, settings)
	run := func(statement string, names ...any) {
		t.Helper()

		for index, name := range names {
			names[index] = pgx.Identifier{fmt.Sprint(name)}.Sanitize()
		}

		if _, runErr := server.Exec(t.Context(), fmt.Sprintf(statement, names...)); runErr != nil {
			t.Fatal(runErr)
		}
	}

	run("CREATE ROLE %s LOGIN PASSWORD 'test' CREATEROLE", migrator)
	run("CREATE ROLE %s LOGIN PASSWORD 'test'", worker)
	run("CREATE ROLE %s LOGIN PASSWORD 'test'", admin)
	run("ALTER DATABASE %s OWNER TO %s", settings.Database, migrator)

	t.Cleanup(func() {
		ctx := context.WithoutCancel(t.Context())
		names := []any{pgx.Identifier{settings.Database}.Sanitize(), pgx.Identifier{settings.Owner}.Sanitize(), pgx.Identifier{migrator}.Sanitize(), pgx.Identifier{worker}.Sanitize(), pgx.Identifier{admin}.Sanitize()}

		if _, dropErr := server.Exec(ctx, fmt.Sprintf("ALTER DATABASE %[1]s OWNER TO CURRENT_USER; DROP OWNED BY %[2]s CASCADE; DROP ROLE %[2]s, %[3]s, %[4]s, %[5]s", names...)); dropErr != nil {
			t.Errorf("the test roles stay: %v", dropErr)
		}
	})

	open := func(login string) *postgres.Database {
		t.Helper()

		used := settings
		used.Username = login

		database, openErr := postgres.Open(t.Context(), used, postgres.WithPassword(func(context.Context) (string, humane.Error) { return "test", nil }))
		if openErr != nil {
			t.Fatal(openErr.Display())
		}

		t.Cleanup(database.Close)

		return database
	}

	// Twice, as with every rollout.
	for range 2 {
		if migrateErr := open(migrator).Migrate(t.Context()); migrateErr != nil {
			t.Fatal(migrateErr.Display())
		}
	}

	// With `store.postgres.migrate: auto` a login without the right to
	// create roles runs it, and finds everything granted.
	if migrateErr := open(worker).Migrate(t.Context()); migrateErr != nil {
		t.Fatal(migrateErr.Display())
	}

	// The worker creates the partition of the day.
	now := time.Now().UTC()
	event := state.Event{RequestID: "req_1", User: "test:eva", Model: "opus", Upstream: "mock", StartedAt: now, Cost: 5}

	if ingestErr := open(worker).Ingest(t.Context(), []state.Charged{{ID: "1-0", Event: event}}); ingestErr != nil {
		t.Fatal(ingestErr.Display())
	}

	if currentErr := open(admin).Current(t.Context()); currentErr != nil {
		t.Error(currentErr.Display())
	}

	var foreign int
	if askErr := server.QueryRow(t.Context(), "SELECT count(*) FROM pg_tables WHERE schemaname = 'public' AND tableowner <> $1", settings.Owner).Scan(&foreign); askErr != nil || foreign != 0 {
		t.Errorf("%d tables belong to somebody else, %v", foreign, askErr)
	}
}
