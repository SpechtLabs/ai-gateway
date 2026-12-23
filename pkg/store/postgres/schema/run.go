package schema

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	humane "github.com/sierrasoftworks/humane-errors-go"
)

const (
	// defaultLock is the advisory lock of a migration. Postgres shares it
	// between all connections to the same database.
	defaultLock = 715_001

	// defaultLockTimeout is how long a statement waits for a table. A change
	// that waits behind a long query makes every later query of that table
	// wait behind itself, so it gives up soon and tries again.
	defaultLockTimeout = 5 * time.Second

	// defaultAttempts is how often a migration is tried when a table is busy.
	defaultAttempts = 20

	// defaultPause is the time between two tries.
	defaultPause = 3 * time.Second

	// lockPause is the time between two questions for the lock of a
	// migration while somebody else holds it.
	lockPause = 200 * time.Millisecond

	// lockNotAvailable is the code Postgres returns when lock_timeout ends
	// the wait for a table.
	lockNotAvailable = "55P03"

	// undefinedColumn is the code Postgres returns for a missing column.
	undefinedColumn = "42703"

	// undefinedTable is the code Postgres returns for a missing table.
	undefinedTable = "42P01"

	// advice is what helps when Postgres doesn't answer.
	advice = "Check that Postgres is up, and look at its log."
)

// Runner applies migrations.
type Runner struct {
	migrations  []Migration
	binary      string
	lock        int64
	lockTimeout time.Duration
	attempts    int
	pause       time.Duration
	progress    func(message string)
	clock       func() time.Time
}

// Option configures a Runner.
type Option func(*Runner)

// WithBinary names the version of the program, which is stored with every
// migration it runs.
func WithBinary(version string) Option {
	return func(runner *Runner) { runner.binary = version }
}

// WithProgress takes a line whenever a step starts or ends.
func WithProgress(progress func(message string)) Option {
	return func(runner *Runner) { runner.progress = progress }
}

// WithLockTimeout sets how long a statement waits for a table before the
// migration starts over.
func WithLockTimeout(timeout time.Duration) Option {
	return func(runner *Runner) { runner.lockTimeout = timeout }
}

// WithPause sets the time between two tries of a migration.
func WithPause(pause time.Duration) Option {
	return func(runner *Runner) { runner.pause = pause }
}

// WithClock replaces the clock that times the migrations.
func WithClock(clock func() time.Time) Option {
	return func(runner *Runner) { runner.clock = clock }
}

// New returns a Runner for the migrations of Load.
func New(migrations []Migration, options ...Option) *Runner {
	runner := &Runner{
		migrations: migrations, binary: "unknown", lock: defaultLock, lockTimeout: defaultLockTimeout,
		attempts: defaultAttempts, pause: defaultPause, progress: func(string) {}, clock: time.Now,
	}

	for _, option := range options {
		option(runner)
	}

	return runner
}

// take waits for the lock of a migration by asking for it again and again.
// Waiting inside one `pg_advisory_lock` would be a statement that runs for
// as long as somebody else migrates, and an index that is built
// `CONCURRENTLY` waits for every running statement to end: the two would
// wait for each other until Postgres ends one of them as a deadlock.
func (runner *Runner) take(ctx context.Context, connection *pgx.Conn) humane.Error {
	for {
		var taken bool

		lockErr := connection.QueryRow(ctx, `SELECT pg_try_advisory_lock($1)`, runner.lock).Scan(&taken)
		if lockErr != nil {
			return humane.Wrap(lockErr, "The lock for migrations could not be taken.", advice)
		}

		if taken {
			return nil
		}

		if waitErr := sleep(ctx, lockPause); waitErr != nil {
			return humane.Wrap(waitErr, "The wait for somebody else's migration was ended.",
				"Run `aigw migrate status` to see how far the other one got, and try again.")
		}
	}
}

// Up applies the migrations the database lacks and finishes the indexes
// that are still being built. It returns what it applied. Several may run
// it at once: the others wait and then find nothing to do.
//
// The connection is used alone and for the whole time, because the lock
// belongs to it.
func (runner *Runner) Up(ctx context.Context, connection *pgx.Conn) ([]Applied, humane.Error) {
	if lockErr := runner.take(ctx, connection); lockErr != nil {
		return nil, lockErr
	}

	// Postgres frees the lock by itself when the connection ends.
	defer func() {
		_, _ = connection.Exec(context.WithoutCancel(ctx), `SELECT pg_advisory_unlock($1)`, runner.lock)
	}()

	if _, prepareErr := connection.Exec(ctx, createRecord); prepareErr != nil {
		return nil, humane.Wrap(prepareErr, "The table that remembers the migrations could not be created.",
			"Check that the login may create tables in the database.", advice)
	}

	status, statusErr := runner.Status(ctx, connection)
	if statusErr != nil {
		return nil, statusErr
	}

	if len(status.Newer) > 0 {
		runner.progress(fmt.Sprintf("The database is at version %d, which is newer than this binary knows. Nothing to do.", status.Version))
	}

	ran := make([]Applied, 0, len(status.Pending))

	for _, next := range status.Pending {
		applied, applyErr := runner.apply(ctx, connection, next)
		if applyErr != nil {
			return ran, applyErr
		}

		ran = append(ran, applied)
	}

	return ran, runner.finishIndexes(ctx, connection)
}

// apply runs one migration, and again while a table it needs is busy.
func (runner *Runner) apply(ctx context.Context, connection *pgx.Conn, next Migration) (Applied, humane.Error) {
	runner.progress(fmt.Sprintf("Applying %s.", next.Name))

	var runErr error

	for attempt := range runner.attempts {
		started := runner.clock()

		if runErr = runner.run(ctx, connection, next, started); runErr == nil {
			took := runner.clock().Sub(started)
			runner.progress(fmt.Sprintf("Applied %s in %s.", next.Name, took.Round(time.Millisecond)))

			return Applied{Version: next.Version, Name: next.Name, Checksum: next.Checksum, AppliedAt: started.UTC(), Duration: took, Binary: runner.binary}, nil
		}

		if !busy(runErr) {
			break
		}

		runner.progress(fmt.Sprintf("%s waits for a table that a long query holds (try %d of %d).", next.Name, attempt+1, runner.attempts))

		if waitErr := sleep(ctx, runner.pause); waitErr != nil {
			break
		}
	}

	if busy(runErr) {
		return Applied{}, humane.Wrap(runErr, fmt.Sprintf("The migration %q could not get its table.", next.Name),
			"A long query or an open transaction holds it. Find it with `SELECT pid, state, query_start, query FROM pg_stat_activity WHERE state <> 'idle' ORDER BY query_start`.",
			"Run the migration again when it has ended.")
	}

	consequence := "Nothing was changed. Correct the cause and run it again."
	if !next.Transaction {
		consequence = "It runs outside of a transaction, so the statements before the failing one stay. Correct the cause and run it again."
	}

	return Applied{}, humane.Wrap(runErr, fmt.Sprintf("The migration %q failed.", next.Name), consequence)
}

func (runner *Runner) run(ctx context.Context, connection *pgx.Conn, next Migration, started time.Time) error {
	if next.Transaction {
		return pgx.BeginFunc(ctx, connection, func(transaction pgx.Tx) error {
			if _, limitErr := transaction.Exec(ctx, runner.limits("SET LOCAL")); limitErr != nil {
				return limitErr
			}

			if _, scriptErr := transaction.Exec(ctx, next.Script); scriptErr != nil {
				return scriptErr
			}

			return runner.record(ctx, transaction, next, started)
		})
	}

	if _, limitErr := connection.Exec(ctx, runner.limits("SET")); limitErr != nil {
		return limitErr
	}

	defer func() {
		_, _ = connection.Exec(context.WithoutCancel(ctx), "RESET lock_timeout; RESET statement_timeout")
	}()

	for _, statement := range Split(next.Script) {
		if _, statementErr := connection.Exec(ctx, statement); statementErr != nil {
			return statementErr
		}
	}

	return runner.record(ctx, connection, next, started)
}

// limits makes statements give up on a busy table, and lets them run as
// long as they need otherwise.
func (runner *Runner) limits(set string) string {
	return fmt.Sprintf("%[1]s lock_timeout = %[2]d; %[1]s statement_timeout = 0", set, runner.lockTimeout.Milliseconds())
}

// executor is a connection or a transaction.
type executor interface {
	Exec(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error)
}

func (runner *Runner) record(ctx context.Context, connection executor, next Migration, started time.Time) error {
	_, recordErr := connection.Exec(ctx, `
		INSERT INTO schema_migrations (version, name, checksum, applied_at, duration_ms, applied_by)
		VALUES ($1, $2, $3, $4, $5, $6)`,
		next.Version, next.Name, next.Checksum, started.UTC(), runner.clock().Sub(started).Milliseconds(), runner.binary)

	return recordErr
}

// busy reports whether Postgres gave up waiting for a table.
func busy(failure error) bool {
	postgres, isPostgres := errors.AsType[*pgconn.PgError](failure)

	return isPostgres && postgres.Code == lockNotAvailable
}

func sleep(ctx context.Context, pause time.Duration) error {
	waiting, cancel := context.WithTimeout(ctx, pause)
	defer cancel()

	<-waiting.Done()

	return ctx.Err()
}
