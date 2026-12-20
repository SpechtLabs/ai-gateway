// Package postgres implements pkg/store with plain SQL.
//
//	postgres.go    the connection
//	migrate.go     brings the tables up to date, with the package schema
//	owner.go       lets several logins share the tables
//	migrations/    the changes, in order
//	partitions.go  the tables that are split by day or by month
//	ingest.go      stores usage events exactly once
//	totals.go      what an event adds to the totals and the sessions
//	identity.go    the IDs of requests as Postgres keeps them
//	restore.go     what an empty Redis has to know
//	admin.go       blocks, grants, the audit log and shadow runs
//	documents.go   prices and published documents
//	filter.go      turns a search into conditions
//	events.go, summary.go, sessions.go, users.go  the questions of the API
package postgres

import (
	"cmp"
	"context"
	"errors"
	"net"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/credential/roots"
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

	// TLS is `disable`, `require`, `verify-ca` or `verify-full`. Sockets
	// don't use it.
	TLS string

	// ServerName is the name the certificate has to be for under
	// `verify-full`. Empty means the host of Address.
	ServerName string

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

	binary   string
	progress func(message string)

	// partitions are the names of the partitions this replica has seen.
	partitions sync.Map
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
	authorities    *roots.Bundle
	dialer         Dialer
	sessionBudgets []string
	binary         string
	progress       func(message string)
}

// WithBinary names the version of the program. A migration records which
// version ran it.
func WithBinary(version string) Option {
	return func(settings *options) { settings.binary = version }
}

// WithProgress takes a line for every step of a migration.
func WithProgress(progress func(message string)) Option {
	return func(settings *options) { settings.progress = progress }
}

// WithPassword sets where passwords come from.
func WithPassword(password Password) Option {
	return func(settings *options) { settings.password = password }
}

// WithAuthorities sets the certificate authorities the server's certificate
// is checked against, under `verify-ca` and `verify-full`. Without them the
// ones of the system decide. They are read again for new connections.
func WithAuthorities(authorities *roots.Bundle) Option {
	return func(settings *options) { settings.authorities = authorities }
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
	chosen := &options{
		password: func(context.Context) (string, humane.Error) { return "", nil },
		binary:   "unknown", progress: func(string) {},
	}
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

	prepared.BeforeConnect = connecting(settings, chosen, prepared.ConnConfig)

	pool, poolErr := pgxpool.NewWithConfig(ctx, prepared)
	if poolErr != nil {
		return nil, humane.Wrap(poolErr, "The connection to Postgres could not be prepared.", "Check `store.postgres` in the configuration.")
	}

	return &Database{
		pool: pool, sessionBudgets: chosen.sessionBudgets, owner: settings.Owner, members: settings.Members,
		binary: chosen.binary, progress: chosen.progress,
	}, nil
}

// connecting returns what prepares every new connection: the password, and
// under `verify-ca` and `verify-full` the certificate authorities to check
// the server against, both as they are at that moment.
func connecting(settings Settings, chosen *options, prepared *pgx.ConnConfig) func(ctx context.Context, connection *pgx.ConnConfig) error {
	// A socket and `disable` have no TLS settings, and `require` checks
	// nothing.
	verifies := prepared.TLSConfig != nil && (settings.TLS == tlsVerifyCA || settings.TLS == tlsVerifyFull)
	if verifies && settings.ServerName != "" {
		prepared.TLSConfig.ServerName = settings.ServerName
	}

	name := cmp.Or(settings.ServerName, hostOf(settings.Address))

	return func(ctx context.Context, connection *pgx.ConnConfig) error {
		password, passwordErr := chosen.password(ctx)
		if passwordErr != nil {
			return passwordErr
		}

		connection.Password = password

		if !verifies || chosen.authorities == nil {
			return nil
		}

		encrypted, encryptedErr := checked(ctx, chosen.authorities, settings.TLS, name)
		if encryptedErr != nil {
			return encryptedErr
		}

		connection.TLSConfig = encrypted

		return nil
	}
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
