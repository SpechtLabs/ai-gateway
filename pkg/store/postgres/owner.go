package postgres

import (
	"context"
	"fmt"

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
		return humane.Wrap(connectErr, "Postgres can't be reached.", advice)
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

	if _, lockErr := transaction.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", lockMigrate); lockErr != nil {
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

	statements := []string{"GRANT " + owner + " TO CURRENT_USER", "GRANT USAGE, CREATE ON SCHEMA public TO " + owner}
	for _, member := range database.members {
		statements = append(statements, "GRANT "+owner+" TO "+pgx.Identifier{member}.Sanitize())
	}

	for _, statement := range statements {
		if _, grantErr := transaction.Exec(ctx, statement); grantErr != nil {
			return grantErr
		}
	}

	return nil
}
