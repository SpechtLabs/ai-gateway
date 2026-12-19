// Package postgrestest gives tests a real Postgres with a fresh database.
package postgrestest

import (
	"cmp"
	"context"
	"crypto/rand"
	"net"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/store/postgres"
)

const (
	// defaultDSN is the server of deploy/compose.test.yaml.
	defaultDSN = "postgres://postgres:test@localhost:5434/aigw?sslmode=disable" //nolint:gosec,golint-sl,nolintlint // The password of a throwaway server.

	setupTimeout = 10 * time.Second
)

// Empty returns the connection settings of a new database without tables. It
// skips the test when there is no server, except in CI.
func Empty(t testing.TB) (postgres.Settings, postgres.Option) { //nolint:golint-sl,nolintlint // It returns the password along with the settings, and sets nothing.
	t.Helper()

	dsn := cmp.Or(os.Getenv("AIGW_TEST_POSTGRES"), defaultDSN)

	ctx, cancel := context.WithTimeout(t.Context(), setupTimeout)
	defer cancel()

	server, connectErr := pgx.Connect(ctx, dsn)
	if connectErr != nil {
		if os.Getenv("CI") != "" {
			t.Fatalf("Postgres is missing in CI: %v", connectErr)
		}

		t.Skipf("no Postgres, start it with `docker compose -f deploy/compose.test.yaml up`: %v", connectErr)
	}

	name := "aigw_test_" + strings.ToLower(rand.Text())
	if _, createErr := server.Exec(ctx, "CREATE DATABASE "+name); createErr != nil {
		t.Fatal(createErr)
	}

	t.Cleanup(func() {
		dropCtx, dropCancel := context.WithTimeout(context.WithoutCancel(t.Context()), setupTimeout)
		defer dropCancel()

		_, dropErr := server.Exec(dropCtx, "DROP DATABASE "+name+" WITH (FORCE)")
		if closeErr := server.Close(dropCtx); dropErr != nil || closeErr != nil {
			t.Errorf("the test database stays: %v, %v", dropErr, closeErr)
		}
	})

	used := server.Config()
	address := net.JoinHostPort(used.Host, strconv.Itoa(int(used.Port)))
	password := func(context.Context) (string, humane.Error) { return used.Password, nil }

	return postgres.Settings{Address: address, Database: name, Username: used.User, TLS: "disable"}, postgres.WithPassword(password)
}

// New returns a store with all tables.
func New(t testing.TB, options ...postgres.Option) *postgres.Database {
	t.Helper()

	settings, password := Empty(t)

	database, openErr := postgres.Open(t.Context(), settings, append(options, password)...)
	if openErr != nil {
		t.Fatal(openErr.Display())
	}

	t.Cleanup(database.Close)

	if migrateErr := database.Migrate(t.Context()); migrateErr != nil {
		t.Fatal(migrateErr.Display())
	}

	return database
}

// Connect opens a plain connection to a database from Empty, to look at the
// tables or to hold locks.
func Connect(t testing.TB, settings postgres.Settings) *pgx.Conn {
	t.Helper()

	server, parseErr := pgx.ParseConfig(cmp.Or(os.Getenv("AIGW_TEST_POSTGRES"), defaultDSN))
	if parseErr != nil {
		t.Fatal(parseErr)
	}

	server.Database = settings.Database

	connection, connectErr := pgx.ConnectConfig(t.Context(), server)
	if connectErr != nil {
		t.Fatal(connectErr)
	}

	t.Cleanup(func() { _ = connection.Close(context.WithoutCancel(t.Context())) })

	return connection
}
