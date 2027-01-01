package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/store"
)

// estimatedFor is how far back estimated requests count.
const estimatedFor = 7 * 24 * time.Hour

// scimPrefix starts the ID of someone an identity provider sent who never
// sent a request. No issuer can have this name.
const scimPrefix = "scim:"

// people is everyone the gateway knows, one row each: who sent a request,
// with what an identity provider sent about them, and then who it sent and
// who never sent a request. Two provisioned users can be linked to one
// person, and then the one that isn't deleted and changed last counts. The
// first %s narrows down the people who sent a request and the second one
// the others, so that a question about one person reads one row.
const people = `
	WITH people AS (
		SELECT users.id, coalesce(nullif(users.name, ''), known.display_name, '') AS name, users.groups, users.first_seen, users.last_seen,
		       known.id AS directory_id, coalesce(known.active AND known.deleted_at IS NULL, true) AS active,
		       coalesce(known.external_id, '') AS external_id, coalesce(known.user_name, '') AS user_name,
		       coalesce(known.email, '') AS email, known.changed_at
		FROM users LEFT JOIN LATERAL (
			SELECT * FROM directory_users
			WHERE directory_users.user_id = users.id AND directory_users.user_id <> '' AND NOT placeholder
			ORDER BY deleted_at IS NOT NULL, changed_at DESC, id LIMIT 1) AS known ON true
		WHERE %s
		UNION ALL
		SELECT '` + scimPrefix + `' || id::text, coalesce(nullif(display_name, ''), user_name), '{}', NULL, NULL,
		       id, active, external_id, user_name, email, changed_at
		FROM directory_users
		WHERE user_id = '' AND NOT placeholder AND deleted_at IS NULL AND %s
	)`

// selectPeople reads the rows a page chose. The start of the days estimated
// requests count is its first parameter. After the two of people, a third
// %s chooses the page.
const selectPeople = people + `, page AS (SELECT * FROM people %s)
	SELECT page.id, page.name, page.groups, page.first_seen, page.last_seen, page.directory_id IS NOT NULL, page.active,
	       page.external_id, page.user_name, page.changed_at,
	       blocks.user_id IS NOT NULL, coalesce(blocks.reason, ''),
	       CASE WHEN page.first_seen IS NULL THEN 0 ELSE (
	           SELECT count(*) FROM usage_events
	           WHERE usage_events.user_id = page.id AND kind = 'estimated' AND started_at >= $1) END,
	       coalesce((
	           SELECT jsonb_agg(jsonb_build_object('id', directory_groups.id::text, 'name', directory_groups.display_name)
	                            ORDER BY lower(directory_groups.display_name), directory_groups.id)
	           FROM directory_members JOIN directory_groups ON directory_groups.id = directory_members.group_id
	           WHERE directory_members.member = page.directory_id), '[]'::jsonb)
	FROM page LEFT JOIN blocks ON blocks.user_id = page.id
	ORDER BY lower(page.name) COLLATE "C", page.id COLLATE "C"`

func scanUser(found pgx.CollectableRow) (v1alpha1.User, error) {
	var (
		user v1alpha1.User
		sent bool
	)

	scanErr := found.Scan(&user.ID, &user.Name, &user.Groups, &user.FirstSeen, &user.LastSeen, &sent, &user.Active,
		&user.ExternalID, &user.UserName, &user.LastSync, &user.Blocked, &user.BlockReason, &user.EstimatedRequests, &user.ProvisionedGroups)

	switch {
	case !sent:
		user.Source = v1alpha1.UserSourceSignIn
	case user.FirstSeen == nil:
		user.Source = v1alpha1.UserSourceSCIM
	default:
		user.Source = v1alpha1.UserSourceBoth
	}

	return user, scanErr
}

// SignedIn records that a person signed in to the web UI, with the name and
// the groups of their token, so that they are a user before their first
// request. A later sign-in replaces both.
func (database *Database) SignedIn(ctx context.Context, user, name string, groups []string, at time.Time) humane.Error {
	if groups == nil {
		groups = []string{}
	}

	_, execErr := database.pool.Exec(ctx, `
		INSERT INTO users (id, name, groups, signed_in_at) VALUES ($1, $2, $3, $4)
		ON CONFLICT (id) DO UPDATE SET
			name         = CASE WHEN excluded.name <> '' THEN excluded.name ELSE users.name END,
			groups       = excluded.groups,
			signed_in_at = excluded.signed_in_at`,
		user, name, groups, at)
	if execErr != nil {
		return humane.Wrap(execErr, "The sign-in could not be recorded.", advice)
	}

	return nil
}

// Users implements store.Reader.
func (database *Database) Users(ctx context.Context, filter store.UserFilter) (v1alpha1.UserList, humane.Error) {
	after, pageErr := decodePage(filter.Page, 2)
	if pageErr != nil {
		return v1alpha1.UserList{}, pageErr
	}

	where := &conditions{arguments: []any{filter.Now.Add(-estimatedFor)}}

	if filter.Text != "" {
		where.add(`strpos(lower(id || ' ' || name || ' ' || user_name || ' ' || external_id || ' ' || email), lower(%s)) > 0`, filter.Text)
	}

	if after != nil {
		where.add(`(lower(name) COLLATE "C", id COLLATE "C") > (lower(%s) COLLATE "C", %s)`, after[0], after[1])
	}

	chosen := where.sql() + fmt.Sprintf(` ORDER BY lower(name) COLLATE "C", id COLLATE "C" LIMIT %d`, pageSize+1)

	rows, queryErr := database.pool.Query(ctx, fmt.Sprintf(selectPeople, "true", "true", chosen), where.arguments...)
	if queryErr != nil {
		return v1alpha1.UserList{}, humane.Wrap(queryErr, "The users could not be read.", advice)
	}

	users, collectErr := pgx.CollectRows(rows, scanUser)
	if collectErr != nil {
		return v1alpha1.UserList{}, humane.Wrap(collectErr, "The users could not be read.", advice)
	}

	list := v1alpha1.UserList{Items: users}
	if len(users) > pageSize {
		last := users[pageSize-1]
		list.Items, list.NextPage = users[:pageSize], encodePage(last.Name, last.ID)
	}

	return list, nil
}

// User implements store.Reader. Someone an identity provider sent keeps
// their first ID, `scim:` and the ID the gateway gave, as a second name
// once they sent a request.
func (database *Database) User(ctx context.Context, identifier string, now time.Time) (v1alpha1.User, humane.Error) {
	missing := notFound("There is no such user.", "Check the ID. The gateway knows people who sent a request and people the identity provider sent.")

	// Nobody who sent a request has an ID that starts like this, because
	// no issuer can have the name.
	seen, sent := `users.id = $2`, `false`

	if given, provisioned := strings.CutPrefix(identifier, scimPrefix); provisioned {
		if uuid.Validate(given) != nil {
			return v1alpha1.User{}, missing
		}

		seen, sent = `users.id = (SELECT user_id FROM directory_users WHERE id = $2::uuid AND user_id <> '' AND NOT placeholder)`, `id = $2::uuid`
		identifier = given
	}

	rows, queryErr := database.pool.Query(ctx, fmt.Sprintf(selectPeople, seen, sent, ""), now.Add(-estimatedFor), identifier)
	if queryErr != nil {
		return v1alpha1.User{}, humane.Wrap(queryErr, "The user could not be read.", advice)
	}

	user, readErr := pgx.CollectExactlyOneRow(rows, scanUser)
	if errors.Is(readErr, pgx.ErrNoRows) {
		return v1alpha1.User{}, missing
	}

	if readErr != nil {
		return v1alpha1.User{}, humane.Wrap(readErr, "The user could not be read.", advice)
	}

	return user, nil
}

// Strangers implements store.Reader.
func (database *Database) Strangers(ctx context.Context, names []string) ([]string, humane.Error) {
	rows, queryErr := database.pool.Query(ctx, `
		SELECT wanted FROM unnest($1::text[]) AS wanted
		WHERE lower(wanted) NOT IN (
			SELECT lower(id) FROM users
			UNION ALL SELECT lower(substr(id, strpos(id, ':') + 1)) FROM users
			UNION ALL SELECT lower(name) FROM users)
		ORDER BY wanted`, names)
	if queryErr != nil {
		return nil, humane.Wrap(queryErr, "The names of the users could not be compared.", advice)
	}

	strangers, collectErr := pgx.CollectRows(rows, pgx.RowTo[string])
	if collectErr != nil {
		return nil, humane.Wrap(collectErr, "The names of the users could not be compared.", advice)
	}

	return strangers, nil
}
