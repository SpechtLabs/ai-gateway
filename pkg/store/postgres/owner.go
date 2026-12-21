package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	humane "github.com/sierrasoftworks/humane-errors-go"
)

// prepareOwner creates the role that owns the tables, and lets the logins act
// as it. Every connection of the pool takes on this role, so it doesn't
// matter which login created a table or a partition.
func (database *Database) prepareOwner(ctx context.Context) humane.Error {
	if database.owner == "" {
		return nil
	}

	// The connections of the pool would already need the role.
	settings := database.pool.Config()
	delete(settings.ConnConfig.RuntimeParams, "role")

	if loginErr := settings.BeforeConnect(ctx, settings.ConnConfig); loginErr != nil {
		return humane.Wrap(loginErr, "The password for Postgres is missing.", "Check `store.postgres.password`.")
	}

	connection, connectErr := pgx.ConnectConfig(ctx, settings.ConnConfig)
	if connectErr != nil {
		return unreachable(connectErr)
	}

	defer func() { _ = connection.Close(context.WithoutCancel(ctx)) }()

	if grantErr := pgx.BeginFunc(ctx, connection, func(transaction pgx.Tx) error { return database.grantOwner(ctx, transaction) }); grantErr != nil {
		return humane.Wrap(grantErr, fmt.Sprintf("The role %q could not be set up.", database.owner),
			"The login of `aigw migrate` needs the right to create roles.", "Check that every login in `store.postgres.members` exists.")
	}

	return nil
}

func (database *Database) grantOwner(ctx context.Context, transaction pgx.Tx) error {
	owner := pgx.Identifier{database.owner}.Sanitize()

	if _, lockErr := transaction.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", lockOwner); lockErr != nil {
		return lockErr
	}

	var exists bool
	if askErr := transaction.QueryRow(ctx, "SELECT EXISTS (SELECT FROM pg_roles WHERE rolname = $1)", database.owner).Scan(&exists); askErr != nil {
		return askErr
	}

	if !exists {
		if _, createErr := transaction.Exec(ctx, "CREATE ROLE "+owner+" NOLOGIN"); createErr != nil {
			return createErr
		}
	}

	// Only what is missing is granted. A login without the right to grant
	// can then run this too, once another login has set everything up, which
	// is what `store.postgres.migrate: auto` needs.
	grants := []struct{ held, statement string }{
		{held: "SELECT pg_has_role(current_user, $1, 'SET')", statement: "GRANT " + owner + " TO CURRENT_USER"},
		{held: "SELECT has_schema_privilege($1, 'public', 'CREATE')", statement: "GRANT USAGE, CREATE ON SCHEMA public TO " + owner},
	}

	for _, wanted := range grants {
		if grantErr := grant(ctx, transaction, wanted.held, wanted.statement, database.owner); grantErr != nil {
			return grantErr
		}
	}

	for _, member := range database.members {
		grantErr := grant(ctx, transaction, "SELECT pg_has_role($2, $1, 'SET')", "GRANT "+owner+" TO "+pgx.Identifier{member}.Sanitize(), database.owner, member)
		if grantErr != nil {
			return grantErr
		}
	}

	return nil
}

// grant runs a statement unless what it grants is held already.
func grant(ctx context.Context, transaction pgx.Tx, held, statement string, arguments ...any) error { //nolint:golint-sl,nolintlint // pgx takes parameters of any type.
	var has bool

	// A login that doesn't exist makes the question fail. The savepoint
	// keeps the transaction usable, and the grant then names the login.
	askErr := pgx.BeginFunc(ctx, transaction, func(asking pgx.Tx) error {
		return asking.QueryRow(ctx, held, arguments...).Scan(&has)
	})
	if askErr == nil && has {
		return nil
	}

	_, grantErr := transaction.Exec(ctx, statement)

	return grantErr
}

// unreachable explains a connection that failed. Two causes have nothing to
// do with a Postgres that is down, and "check that it is up" sends people
// the wrong way: a password that could not be read, and a server without
// TLS.
func unreachable(cause error) humane.Error {
	if _, explained := errors.AsType[humane.Error](cause); explained {
		return humane.Wrap(cause, "The password for Postgres could not be read.", "Check `store.postgres.password`.")
	}

	if strings.Contains(cause.Error(), "server refused TLS connection") {
		return humane.Wrap(cause, "Postgres answers without TLS, and `store.postgres.tls` asks for it.",
			"Turn TLS on at the server.",
			"For a database on this machine alone, set `store.postgres.tls: disable`.")
	}

	return humane.Wrap(cause, "Postgres can't be reached.", advice)
}
