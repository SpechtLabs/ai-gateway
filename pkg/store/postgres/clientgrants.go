package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/mcp/issuer"
)

var _ issuer.Grants = (*Database)(nil)

const (
	// registeredClients is how many clients may have registered
	// themselves at once. The route that adds one takes no sign-in.
	registeredClients = 5000

	// unusedClient is how long a registered client stays without anybody
	// using it.
	unusedClient = 30 * 24 * time.Hour

	// tokenKept is how long the digests of a used refresh token stay: as
	// long as the access token that came with it can still work.
	tokenKept = 2 * issuer.AccessLifetime

	grantColumns = `id, user_id, client_id, client_name, server, person, created_at, used_at, expires_at`

	// qualifiedGrantColumns are the same for a query that joins the
	// tokens, which have a `created_at` too.
	qualifiedGrantColumns = `grants.id, grants.user_id, grants.client_id, grants.client_name, grants.server, grants.person, grants.created_at, grants.used_at, grants.expires_at`
)

func scanClientGrant(row pgx.Row, more ...any) (issuer.Grant, error) {
	var (
		grant  issuer.Grant
		user   string
		person []byte
	)

	targets := append([]any{&grant.ID, &user, &grant.ClientID, &grant.ClientName, &grant.Server, &person, &grant.CreatedAt, &grant.UsedAt, &grant.ExpiresAt}, more...)
	if scanErr := row.Scan(targets...); scanErr != nil {
		return grant, scanErr
	}

	if decodeErr := json.Unmarshal(person, &grant.Person); decodeErr != nil {
		return grant, decodeErr
	}

	grant.CreatedAt, grant.UsedAt, grant.ExpiresAt = grant.CreatedAt.UTC(), grant.UsedAt.UTC(), grant.ExpiresAt.UTC()

	return grant, nil
}

// StartGrant implements issuer.Grants.
func (database *Database) StartGrant(ctx context.Context, grant issuer.Grant, first issuer.Renewal) humane.Error {
	person, encodeErr := json.Marshal(grant.Person)
	if encodeErr != nil {
		return humane.Wrap(encodeErr, "The grant of an MCP client could not be written.", advice)
	}

	createErr := database.transact(ctx, func(transaction pgx.Tx) error {
		if _, insertErr := transaction.Exec(ctx, `
			INSERT INTO mcp_client_grants (`+grantColumns+`) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
			grant.ID, cleanText(grant.Person.ID), cleanText(grant.ClientID), cleanText(grant.ClientName), grant.Server, person,
			grant.CreatedAt, grant.UsedAt, grant.ExpiresAt); insertErr != nil {
			return insertErr
		}

		_, tokenErr := transaction.Exec(ctx, `INSERT INTO mcp_client_tokens (grant_id, created_at, refresh, access) VALUES ($1, $2, $3, $4)`,
			grant.ID, first.CreatedAt, first.Refresh, first.Access)
		if tokenErr != nil {
			return tokenErr
		}

		_, usedErr := transaction.Exec(ctx, `UPDATE mcp_clients SET used_at = $2 WHERE id = $1`, grant.ClientID, grant.CreatedAt)

		return usedErr
	})
	if createErr != nil {
		return humane.Wrap(createErr, "The grant of an MCP client could not be stored.", advice)
	}

	return nil
}

// Renewal implements issuer.Grants.
func (database *Database) Renewal(ctx context.Context, refresh string) (issuer.Grant, issuer.Renewal, bool, humane.Error) {
	var superseded *time.Time

	renewal := issuer.Renewal{Refresh: refresh}

	grant, scanErr := scanClientGrant(database.pool.QueryRow(ctx, `
		SELECT `+qualifiedGrantColumns+`, tokens.access, tokens.created_at, tokens.superseded_at
		FROM mcp_client_tokens tokens JOIN mcp_client_grants grants ON grants.id = tokens.grant_id WHERE tokens.refresh = $1`, refresh),
		&renewal.Access, &renewal.CreatedAt, &superseded)
	if errors.Is(scanErr, pgx.ErrNoRows) {
		return grant, renewal, false, nil
	}

	if scanErr != nil {
		return grant, renewal, false, humane.Wrap(scanErr, "The grant of an MCP client could not be read.", advice)
	}

	if superseded != nil {
		renewal.SupersededAt = superseded.UTC()
	}

	return grant, renewal, true, nil
}

// Renew implements issuer.Grants.
func (database *Database) Renew(ctx context.Context, grant, used string, next issuer.Renewal) humane.Error {
	renewErr := database.transact(ctx, func(transaction pgx.Tx) error {
		// Whoever came first set the time. A second process that renews
		// with the same token inside the grace period leaves it alone.
		if _, markErr := transaction.Exec(ctx, `
			UPDATE mcp_client_tokens SET superseded_at = $3 WHERE refresh = $2 AND grant_id = $1 AND superseded_at IS NULL`,
			grant, used, next.CreatedAt); markErr != nil {
			return markErr
		}

		if _, insertErr := transaction.Exec(ctx, `INSERT INTO mcp_client_tokens (grant_id, created_at, refresh, access) VALUES ($1, $2, $3, $4)`,
			grant, next.CreatedAt, next.Refresh, next.Access); insertErr != nil {
			return insertErr
		}

		if _, pruneErr := transaction.Exec(ctx, `DELETE FROM mcp_client_tokens WHERE grant_id = $1 AND superseded_at < $2`,
			grant, next.CreatedAt.Add(-tokenKept)); pruneErr != nil {
			return pruneErr
		}

		_, usedErr := transaction.Exec(ctx, `UPDATE mcp_client_grants SET used_at = $2 WHERE id = $1`, grant, next.CreatedAt)

		return usedErr
	})
	if renewErr != nil {
		return humane.Wrap(renewErr, "The next tokens of an MCP client could not be stored.", advice)
	}

	return nil
}

// GrantsOf implements issuer.Grants.
func (database *Database) GrantsOf(ctx context.Context, user string, now time.Time) ([]issuer.Grant, humane.Error) {
	rows, queryErr := database.pool.Query(ctx, `
		SELECT `+grantColumns+` FROM mcp_client_grants WHERE user_id = $1 AND expires_at > $2 ORDER BY used_at DESC, id`, user, now)
	if queryErr != nil {
		return nil, humane.Wrap(queryErr, "The MCP clients of a person could not be read.", advice)
	}

	grants, collectErr := pgx.CollectRows(rows, func(row pgx.CollectableRow) (issuer.Grant, error) { return scanClientGrant(row) })
	if collectErr != nil {
		return nil, humane.Wrap(collectErr, "The MCP clients of a person could not be read.", advice)
	}

	return grants, nil
}

// EndGrant implements issuer.Grants.
func (database *Database) EndGrant(ctx context.Context, id, user string) (issuer.Grant, []string, bool, humane.Error) {
	var gone deletedGrant

	revokeErr := database.transact(ctx, func(transaction pgx.Tx) error {
		var deleteErr error

		gone, deleteErr = deleteClientGrant(ctx, transaction, id, user)

		return deleteErr
	})
	if revokeErr != nil {
		return issuer.Grant{}, nil, false, humane.Wrap(revokeErr, "The grant of an MCP client could not be deleted.", advice)
	}

	return gone.grant, gone.tokens, gone.found, nil
}

// GrantOfAccess implements issuer.Grants.
func (database *Database) GrantOfAccess(ctx context.Context, access string) (string, bool, humane.Error) {
	var grant string

	scanErr := database.pool.QueryRow(ctx, `SELECT grant_id::text FROM mcp_client_tokens WHERE access = $1`, access).Scan(&grant)
	if errors.Is(scanErr, pgx.ErrNoRows) {
		return "", false, nil
	}

	if scanErr != nil {
		return "", false, humane.Wrap(scanErr, "The grant of an MCP client could not be read.", advice)
	}

	return grant, true, nil
}

// RegisterClient implements issuer.Grants.
func (database *Database) RegisterClient(ctx context.Context, client issuer.Client, now time.Time) (bool, humane.Error) {
	redirects, encodeErr := json.Marshal(client.Redirects)
	if encodeErr != nil {
		return false, humane.Wrap(encodeErr, "The MCP client could not be written.", advice)
	}

	tag, insertErr := database.pool.Exec(ctx, `
		INSERT INTO mcp_clients (created_at, used_at, id, name, redirects)
		SELECT $1, $1, $2, $3, $4 WHERE (SELECT count(*) FROM mcp_clients) < $5`,
		now, client.ID, cleanText(client.Name), redirects, registeredClients)
	if insertErr != nil {
		return false, humane.Wrap(insertErr, "The MCP client could not be stored.", advice)
	}

	return tag.RowsAffected() == 1, nil
}

// RegisteredClient implements issuer.Grants.
func (database *Database) RegisteredClient(ctx context.Context, id string) (issuer.Client, bool, humane.Error) {
	var redirects []byte

	client := issuer.Client{ID: id, Source: issuer.SourceRegistered}

	scanErr := database.pool.QueryRow(ctx, `SELECT name, redirects FROM mcp_clients WHERE id = $1`, id).Scan(&client.Name, &redirects)
	if errors.Is(scanErr, pgx.ErrNoRows) {
		return client, false, nil
	}

	if scanErr == nil {
		scanErr = json.Unmarshal(redirects, &client.Redirects)
	}

	if scanErr != nil {
		return client, false, humane.Wrap(scanErr, "The MCP client could not be read.", advice)
	}

	return client, true, nil
}

// ExpireClientGrants implements store.Worker.
func (database *Database) ExpireClientGrants(ctx context.Context, now time.Time) humane.Error {
	if _, deleteErr := database.pool.Exec(ctx, `DELETE FROM mcp_client_grants WHERE expires_at <= $1`, now); deleteErr != nil {
		return humane.Wrap(deleteErr, "Grants of MCP clients that have ended could not be deleted.", advice)
	}

	if _, deleteErr := database.pool.Exec(ctx, `
		DELETE FROM mcp_clients WHERE used_at < $1 AND NOT EXISTS (SELECT 1 FROM mcp_client_grants WHERE client_id = mcp_clients.id)`,
		now.Add(-unusedClient)); deleteErr != nil {
		return humane.Wrap(deleteErr, "MCP clients nobody uses could not be deleted.", advice)
	}

	return nil
}

// deletedGrant is a grant that was deleted, with the access tokens it had.
type deletedGrant struct {
	grant  issuer.Grant
	tokens []string
	found  bool
}

// deleteClientGrant deletes a grant, of one person if `user` is set.
func deleteClientGrant(ctx context.Context, transaction pgx.Tx, id, user string) (deletedGrant, error) {
	rows, queryErr := transaction.Query(ctx, `
		SELECT access FROM mcp_client_tokens JOIN mcp_client_grants ON id = grant_id
		WHERE grant_id = $1 AND ($2 = '' OR user_id = $2)`, id, user)
	if queryErr != nil {
		return deletedGrant{}, queryErr
	}

	tokens, collectErr := pgx.CollectRows(rows, pgx.RowTo[string])
	if collectErr != nil {
		return deletedGrant{}, collectErr
	}

	grant, scanErr := scanClientGrant(transaction.QueryRow(ctx, `
		DELETE FROM mcp_client_grants WHERE id = $1 AND ($2 = '' OR user_id = $2) RETURNING `+grantColumns, id, user))
	if errors.Is(scanErr, pgx.ErrNoRows) {
		return deletedGrant{}, nil
	}

	return deletedGrant{grant: grant, tokens: tokens, found: scanErr == nil}, scanErr
}
