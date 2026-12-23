package postgres

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// SaveVault implements store.Worker. An entry replaces the one before it
// only with a higher version, so storing one twice, or two in the wrong
// order, changes nothing.
func (database *Database) SaveVault(ctx context.Context, entries []state.Vaulted) humane.Error {
	if len(entries) == 0 {
		return nil
	}

	batch := &pgx.Batch{}

	for _, entry := range entries {
		var expires *time.Time
		if !entry.ExpiresAt.IsZero() {
			expires = &entry.ExpiresAt
		}

		scopes := entry.Scopes
		if scopes == nil {
			scopes = []string{}
		}

		batch.Queue(`
			INSERT INTO mcp_vault (version, connected_at, updated_at, expires_at, deleted, kind, user_id, server, issuer, state, scopes, sealed)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
			ON CONFLICT (kind, user_id, server) DO UPDATE SET
				version = excluded.version, connected_at = excluded.connected_at, updated_at = excluded.updated_at,
				expires_at = excluded.expires_at, deleted = excluded.deleted, issuer = excluded.issuer, state = excluded.state,
				scopes = excluded.scopes, sealed = excluded.sealed
			WHERE mcp_vault.version < excluded.version`,
			entry.Version, entry.ConnectedAt, entry.UpdatedAt, expires, entry.Deleted, entry.Kind, cleanText(entry.User), entry.Server,
			cleanText(entry.Issuer), entry.State, scopes, entry.Sealed)
	}

	if saveErr := database.pool.SendBatch(ctx, batch).Close(); saveErr != nil {
		return humane.Wrap(saveErr, "The sign-ins at MCP servers could not be stored.", advice)
	}

	return nil
}

// Vault implements store.Worker. It returns every entry, the removed ones
// too: Redis needs their versions to refuse an older copy.
func (database *Database) Vault(ctx context.Context) ([]state.Vaulted, humane.Error) {
	rows, queryErr := database.pool.Query(ctx, `
		SELECT version, connected_at, updated_at, expires_at, deleted, kind, user_id, server, issuer, state, scopes, sealed
		FROM mcp_vault ORDER BY kind, user_id, server`)
	if queryErr != nil {
		return nil, humane.Wrap(queryErr, "The sign-ins at MCP servers could not be read.", advice)
	}

	defer rows.Close()

	entries := []state.Vaulted{}

	for rows.Next() {
		var (
			entry   state.Vaulted
			expires *time.Time
		)

		if scanErr := rows.Scan(&entry.Version, &entry.ConnectedAt, &entry.UpdatedAt, &expires, &entry.Deleted, &entry.Kind, &entry.User,
			&entry.Server, &entry.Issuer, &entry.State, &entry.Scopes, &entry.Sealed); scanErr != nil {
			return nil, humane.Wrap(scanErr, "A sign-in at an MCP server could not be read.", advice)
		}

		if expires != nil {
			entry.ExpiresAt = expires.UTC()
		}

		entry.ConnectedAt, entry.UpdatedAt = entry.ConnectedAt.UTC(), entry.UpdatedAt.UTC()

		if len(entry.Scopes) == 0 {
			entry.Scopes = nil
		}

		entries = append(entries, entry)
	}

	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, humane.Wrap(rowsErr, "The sign-ins at MCP servers could not be read.", advice)
	}

	return entries, nil
}
