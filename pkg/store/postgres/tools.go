package postgres

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/store"
)

var _ store.Tools = (*Database)(nil)

// SeeTools implements store.Tools.
func (database *Database) SeeTools(ctx context.Context, check store.ToolCheck, seen []store.PinnedTool) humane.Error {
	skipped := check.Skipped
	if skipped == nil {
		skipped = []store.SkippedTool{}
	}

	encoded, _ := json.Marshal(skipped)

	saveErr := database.transact(ctx, func(transaction pgx.Tx) error {
		_, checkErr := transaction.Exec(ctx, `
			INSERT INTO mcp_tool_checks (checked_at, server, checked_by, problem, skipped) VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (server) DO UPDATE SET checked_at = excluded.checked_at, checked_by = excluded.checked_by,
				problem = excluded.problem, skipped = excluded.skipped`,
			check.At, check.Server, cleanText(check.By), cleanText(check.Problem), encoded)
		if checkErr != nil || check.Problem != "" {
			return checkErr
		}

		names := make([]string, 0, len(seen))

		for _, tool := range seen {
			names = append(names, tool.Name)

			// seen_at stays for a definition that is listed as before.
			if _, upsertErr := transaction.Exec(ctx, `
				INSERT INTO mcp_tools (server, name, seen, seen_hash, seen_at, cleaned) VALUES ($1, $2, $3, $4, $5, $6)
				ON CONFLICT (server, name) DO UPDATE SET seen = excluded.seen, seen_hash = excluded.seen_hash, cleaned = excluded.cleaned,
					seen_at = CASE WHEN mcp_tools.seen_hash = excluded.seen_hash THEN mcp_tools.seen_at ELSE excluded.seen_at END`,
				check.Server, tool.Name, string(tool.Seen), tool.SeenHash, check.At, tool.Cleaned); upsertErr != nil {
				return upsertErr
			}
		}

		if _, goneErr := transaction.Exec(ctx, `
			UPDATE mcp_tools SET seen = NULL, seen_hash = '', seen_at = $3, cleaned = 0
			WHERE server = $1 AND seen IS NOT NULL AND NOT (name = ANY($2))`, check.Server, names, check.At); goneErr != nil {
			return goneErr
		}

		// A tool that is neither listed nor approved is nothing.
		_, forgetErr := transaction.Exec(ctx, `DELETE FROM mcp_tools WHERE server = $1 AND seen IS NULL AND approved IS NULL`, check.Server)

		return forgetErr
	})
	if saveErr != nil {
		return humane.Wrap(saveErr, "The tools of the MCP server "+check.Server+" could not be stored.", advice)
	}

	return nil
}

const selectTools = `
	SELECT server, name, seen, seen_hash, seen_at, cleaned, approved, approved_hash, approved_by, approved_at
	FROM mcp_tools `

func scanTool(found pgx.CollectableRow) (store.PinnedTool, error) {
	var (
		tool               store.PinnedTool
		seen, approved     *string
		seenAt, approvedAt *time.Time
	)

	scanErr := found.Scan(&tool.Server, &tool.Name, &seen, &tool.SeenHash, &seenAt, &tool.Cleaned, &approved, &tool.ApprovedHash, &tool.ApprovedBy, &approvedAt)

	if seen != nil {
		tool.Seen = []byte(*seen)
	}

	if approved != nil {
		tool.Approved = []byte(*approved)
	}

	if seenAt != nil {
		tool.SeenAt = seenAt.UTC()
	}

	if approvedAt != nil {
		tool.ApprovedAt = approvedAt.UTC()
	}

	return tool, scanErr
}

// Tools implements store.Tools.
func (database *Database) Tools(ctx context.Context, server string) ([]store.PinnedTool, store.ToolCheck, humane.Error) {
	rows, queryErr := database.pool.Query(ctx, selectTools+`WHERE server = $1 ORDER BY name`, server)
	if queryErr != nil {
		return nil, store.ToolCheck{}, humane.Wrap(queryErr, "The tools of the MCP server "+server+" could not be read.", advice)
	}

	tools, collectErr := pgx.CollectRows(rows, scanTool)
	if collectErr != nil {
		return nil, store.ToolCheck{}, humane.Wrap(collectErr, "The tools of the MCP server "+server+" could not be read.", advice)
	}

	checks, _, checksErr := database.toolChecks(ctx, server)
	if checksErr != nil {
		return nil, store.ToolCheck{}, checksErr
	}

	check := store.ToolCheck{}
	if len(checks) == 1 {
		check = checks[0]
	}

	return tools, check, nil
}

// ApprovedTools implements store.Tools.
func (database *Database) ApprovedTools(ctx context.Context) ([]store.PinnedTool, humane.Error) {
	rows, queryErr := database.pool.Query(ctx, selectTools+`WHERE approved IS NOT NULL ORDER BY server, name`)
	if queryErr != nil {
		return nil, humane.Wrap(queryErr, "The approved tools of the MCP servers could not be read.", advice)
	}

	tools, collectErr := pgx.CollectRows(rows, scanTool)
	if collectErr != nil {
		return nil, humane.Wrap(collectErr, "The approved tools of the MCP servers could not be read.", advice)
	}

	return tools, nil
}

// ToolChecks implements store.Tools.
func (database *Database) ToolChecks(ctx context.Context) ([]store.ToolCheck, map[string]int, humane.Error) {
	return database.toolChecks(ctx, "")
}

// toolChecks reads the checks of one server, or of all with an empty name.
func (database *Database) toolChecks(ctx context.Context, server string) ([]store.ToolCheck, map[string]int, humane.Error) {
	problem := "The checks of the MCP servers' tools could not be read."

	rows, queryErr := database.pool.Query(ctx, `
		SELECT server, checked_at, checked_by, problem, skipped FROM mcp_tool_checks WHERE $1 = '' OR server = $1 ORDER BY server`, server)
	if queryErr != nil {
		return nil, nil, humane.Wrap(queryErr, problem, advice)
	}

	checks, collectErr := pgx.CollectRows(rows, func(found pgx.CollectableRow) (store.ToolCheck, error) {
		var (
			check   store.ToolCheck
			skipped []byte
		)

		if scanErr := found.Scan(&check.Server, &check.At, &check.By, &check.Problem, &skipped); scanErr != nil {
			return check, scanErr
		}

		check.At = check.At.UTC()

		if decodeErr := json.Unmarshal(skipped, &check.Skipped); decodeErr != nil {
			return check, decodeErr
		}

		if len(check.Skipped) == 0 {
			check.Skipped = nil
		}

		return check, nil
	})
	if collectErr != nil {
		return nil, nil, humane.Wrap(collectErr, problem, advice)
	}

	waiting := map[string]int{}

	counted, countErr := database.pool.Query(ctx, `
		SELECT server, count(*) FROM mcp_tools
		WHERE ($1 = '' OR server = $1) AND seen_hash <> approved_hash AND NOT (approved IS NULL AND approved_by <> '')
		GROUP BY server`, server)
	if countErr != nil {
		return nil, nil, humane.Wrap(countErr, problem, advice)
	}

	var (
		name  string
		count int
	)

	if _, eachErr := pgx.ForEachRow(counted, []any{&name, &count}, func() error {
		waiting[name] = count

		return nil
	}); eachErr != nil {
		return nil, nil, humane.Wrap(eachErr, problem, advice)
	}

	return checks, waiting, nil
}

// ApproveTools implements store.Tools.
func (database *Database) ApproveTools(ctx context.Context, server string, hashes map[string]string, entry v1alpha1.AuditEntry) ([]string, humane.Error) {
	var approved []string

	changeErr := database.transact(ctx, func(transaction pgx.Tx) error {
		approved = approved[:0]

		for _, name := range slices.Sorted(maps.Keys(hashes)) {
			// The hash is what the administrator looked at. A definition
			// the server changed since is not approved by this.
			changed, approveErr := transaction.Exec(ctx, `
				UPDATE mcp_tools SET approved = seen, approved_hash = seen_hash, approved_by = $4, approved_at = $5
				WHERE server = $1 AND name = $2 AND seen_hash = $3 AND seen_hash <> approved_hash`, server, name, hashes[name], cleanText(entry.Actor), entry.At)
			if approveErr != nil {
				return approveErr
			}

			if changed.RowsAffected() > 0 {
				approved = append(approved, name)
			}
		}

		if len(approved) == 0 {
			return nil
		}

		if _, forgetErr := transaction.Exec(ctx, `DELETE FROM mcp_tools WHERE server = $1 AND seen IS NULL AND approved IS NULL`, server); forgetErr != nil {
			return forgetErr
		}

		return audit(ctx, transaction, store.NamingTools(entry, approved))
	})
	if changeErr != nil {
		return nil, humane.Wrap(changeErr, "The approval of the tools of the MCP server "+server+" could not be stored.", advice)
	}

	return approved, nil
}

// RevokeTools implements store.Tools.
func (database *Database) RevokeTools(ctx context.Context, server string, names []string, entry v1alpha1.AuditEntry) ([]string, humane.Error) {
	var revoked []string

	changeErr := database.transact(ctx, func(transaction pgx.Tx) error {
		rows, revokeErr := transaction.Query(ctx, `
			UPDATE mcp_tools SET approved = NULL, approved_hash = '', approved_by = $3, approved_at = $4
			WHERE server = $1 AND name = ANY($2) AND approved IS NOT NULL RETURNING name`, server, names, cleanText(entry.Actor), entry.At)
		if revokeErr != nil {
			return revokeErr
		}

		found, collectErr := pgx.CollectRows(rows, pgx.RowTo[string])
		if collectErr != nil {
			return collectErr
		}

		slices.Sort(found)
		revoked = found

		if len(revoked) == 0 {
			return nil
		}

		if _, forgetErr := transaction.Exec(ctx, `DELETE FROM mcp_tools WHERE server = $1 AND seen IS NULL AND approved IS NULL`, server); forgetErr != nil {
			return forgetErr
		}

		return audit(ctx, transaction, store.NamingTools(entry, revoked))
	})
	if changeErr != nil {
		return nil, humane.Wrap(changeErr, "The approval of the tools of the MCP server "+server+" could not be taken back.", advice)
	}

	return revoked, nil
}
