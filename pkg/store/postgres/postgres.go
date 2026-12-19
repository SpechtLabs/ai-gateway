// Package postgres implements pkg/store with plain SQL.
//
//	postgres.go    the connection
//	migrate.go     brings the tables up to date
//	owner.go       lets several logins share the tables
//	migrations/    the changes, in order
//	partitions.go  one partition of usage events per day
//	ingest.go      stores usage events exactly once
//	totals.go      what an event adds to sessions and hourly totals
//	cursor.go      numbers stored events for pollers
//	restore.go     what an empty Redis has to know
//	admin.go       blocks, grants, the audit log and shadow runs
//	documents.go   prices and published documents
//	filter.go      turns a search into conditions
//	events.go, summary.go, sessions.go, users.go  the questions of the API
package postgres

import (
	"context"
	"errors"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/store"
)

const (
	// connectTimeout bounds the login to Postgres.
	connectTimeout = 10 * time.Second

	// statementTimeout ends statements in Postgres, even if we are gone.
	statementTimeout = "60s"

	// maxAttempts is how often a transaction runs when Postgres stopped it
	// because of another one.
	maxAttempts = 5

	// advice is what helps when Postgres doesn't answer.
	advice = "Check that Postgres is up, and look at its log."
)

// Settings locate the database.
type Settings struct {
	// Address is host:port, or the directory of a socket such as
	// `/cloudsql/project:region:instance`.
	Address string

	// Database is the name of the database.
	Database string

	// Username is the login.
	Username string

	// TLS is `disable`, `require` or `verify-full`. Sockets don't use it.
	TLS string

	// Owner is a role that owns the tables, if several logins share them.
	// Every connection acts as it. Migrate creates it.
	Owner string

	// Members are the logins that Migrate lets act as the owner.
	Members []string
}

// Password returns the password for a new connection. It is asked every
// time, because the tokens of cloud logins expire.
type Password func(ctx context.Context) (string, humane.Error)

// Dialer opens the network connection, for example to Cloud SQL.
type Dialer func(ctx context.Context, network, address string) (net.Conn, error)

// Database keeps everything in Postgres.
type Database struct {
	pool           *pgxpool.Pool
	sessionBudgets []string

	owner   string
	members []string
}

var (
	_ store.Schema    = (*Database)(nil)
	_ store.Worker    = (*Database)(nil)
	_ store.Documents = (*Database)(nil)
	_ store.Reader    = (*Database)(nil)
	_ store.Writer    = (*Database)(nil)
)

// Option configures a Database.
type Option func(*options)

type options struct {
	password       Password
	dialer         Dialer
	sessionBudgets []string
}

// WithPassword sets where passwords come from.
func WithPassword(password Password) Option {
	return func(settings *options) { settings.password = password }
}

// WithDialer replaces the network connection.
func WithDialer(dialer Dialer) Option {
	return func(settings *options) { settings.dialer = dialer }
}

// WithSessionBudgets names the budgets with a session window. Restoring has
// to open their windows again.
func WithSessionBudgets(names []string) Option {
	return func(settings *options) { settings.sessionBudgets = names }
}

// Open prepares the connection. It connects on first use, so it only fails
// when the settings are wrong.
func Open(ctx context.Context, settings Settings, opts ...Option) (*Database, humane.Error) {
	chosen := &options{password: func(context.Context) (string, humane.Error) { return "", nil }}
	for _, option := range opts {
		option(chosen)
	}

	prepared, parseErr := pgxpool.ParseConfig(address(settings))
	if parseErr != nil {
		// The cause repeats the settings, which hold no password.
		return nil, humane.Wrap(parseErr, "The settings of Postgres are wrong.", "Check `store.postgres` in the configuration.")
	}

	prepared.ConnConfig.ConnectTimeout = connectTimeout
	prepared.ConnConfig.RuntimeParams["statement_timeout"] = statementTimeout
	prepared.ConnConfig.RuntimeParams["idle_in_transaction_session_timeout"] = statementTimeout
	prepared.ConnConfig.RuntimeParams["timezone"] = "UTC"

	if settings.Owner != "" {
		prepared.ConnConfig.RuntimeParams["role"] = settings.Owner
	}

	if chosen.dialer != nil {
		prepared.ConnConfig.DialFunc = pgconn.DialFunc(chosen.dialer)
	}

	prepared.BeforeConnect = func(connectCtx context.Context, connection *pgx.ConnConfig) error {
		password, passwordErr := chosen.password(connectCtx)
		if passwordErr != nil {
			return passwordErr
		}

		connection.Password = password

		return nil
	}

	pool, poolErr := pgxpool.NewWithConfig(ctx, prepared)
	if poolErr != nil {
		return nil, humane.Wrap(poolErr, "The connection to Postgres could not be prepared.", "Check `store.postgres` in the configuration.")
	}

	return &Database{pool: pool, sessionBudgets: chosen.sessionBudgets, owner: settings.Owner, members: settings.Members}, nil
}

// address writes the settings the way pgx reads them.
func address(settings Settings) string {
	host, port := settings.Address, "5432"

	if !strings.HasPrefix(host, "/") {
		if name, number, splitErr := net.SplitHostPort(host); splitErr == nil {
			host, port = name, number
		}
	}

	values := url.Values{
		"host": {host}, "port": {port}, "user": {settings.Username},
		"sslmode": {settings.TLS}, "application_name": {"aigw"},
	}

	return (&url.URL{Scheme: "postgres", Path: "/" + settings.Database, RawQuery: values.Encode()}).String()
}

// Close ends all connections.
func (database *Database) Close() {
	database.pool.Close()
}

// transact runs work in a transaction. It starts over when Postgres stopped
// it because it got in the way of another one, so work must not keep
// anything between two runs.
func (database *Database) transact(ctx context.Context, work func(transaction pgx.Tx) error) error {
	var workErr error

	for range maxAttempts {
		workErr = pgx.BeginFunc(ctx, database.pool, work)

		// 40001 is a serialization failure, 40P01 a deadlock.
		failure, isPostgres := errors.AsType[*pgconn.PgError](workErr)
		if !isPostgres || (failure.Code != "40001" && failure.Code != "40P01") {
			return workErr
		}
	}

	return workErr
}
