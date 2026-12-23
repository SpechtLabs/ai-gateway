package postgres

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"
	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
)

const (
	// tokenPrefix starts the ID of a group that comes from tokens.
	tokenPrefix = "token:"

	// maxPeople is how many members of a group are shown.
	maxPeople = 1000

	// selectGroups reads the provisioned groups. A member the identity
	// provider named before it sent the user doesn't count.
	selectGroups = `
		SELECT directory_groups.id::text, external_id, display_name, 'scim', coalesce(counted.members, 0),
		       greatest(changed_at, counted.joined)
		FROM directory_groups LEFT JOIN (
			SELECT directory_members.group_id, max(directory_members.added_at) AS joined,
			       count(*) FILTER (WHERE NOT directory_users.placeholder AND directory_users.deleted_at IS NULL) AS members
			FROM directory_members JOIN directory_users ON directory_users.id = directory_members.member
			GROUP BY directory_members.group_id) AS counted ON counted.group_id = directory_groups.id `

	// provisionedNames are the names rules can use for a provisioned group:
	// its name, unless that looks like an object ID, the ID of the identity
	// provider, and without one the ID the gateway gave. None of them is
	// ever NULL, so Postgres can hash them for a NOT IN.
	provisionedNames = `
		SELECT display_name FROM directory_groups WHERE display_name !~* '` + objectID + `'
		UNION ALL SELECT external_id FROM directory_groups WHERE external_id <> ''
		UNION ALL SELECT id::text FROM directory_groups WHERE external_id = ''`

	// selectRoleGroups reads the groups of tokens. A person's groups hold
	// their provisioned groups too, which are left out here.
	selectRoleGroups = `
		SELECT '` + tokenPrefix + `' || carried, '', carried, 'token', count(*), NULL::timestamptz
		FROM users, unnest(users.groups) AS carried
		WHERE carried NOT IN (` + provisionedNames + `) `

	// groupsList reads every group, sorted by name.
	groupsList = `SELECT * FROM (` + selectGroups + ` UNION ALL ` + selectRoleGroups + ` GROUP BY carried) AS found (id, external_id, name)
		ORDER BY lower(name) COLLATE "C", id COLLATE "C"`

	// groupByAnyName ends selectGroups for one group. The gateway's own ID
	// wins over the identity provider's, and that one over the name.
	groupByAnyName = `
		WHERE $1 <> '' AND (directory_groups.id::text = $1 OR external_id = $1 OR display_name = $1)
		ORDER BY directory_groups.id::text = $1 DESC, external_id = $1 DESC LIMIT 1`

	// roleGroupByName ends selectRoleGroups for one group.
	roleGroupByName = ` AND carried = $1 GROUP BY carried`

	// rolePeople reads the people whose last token had a group.
	rolePeople = `
		SELECT users.id, users.name, true FROM users WHERE users.groups @> ARRAY[$1::text]
		ORDER BY lower(users.name) COLLATE "C", users.id COLLATE "C" LIMIT $2`

	// provisionedPeople reads the members of a provisioned group.
	provisionedPeople = `
		SELECT * FROM (
			SELECT coalesce(users.id, '` + scimPrefix + `' || directory_users.id::text),
			       coalesce(nullif(users.name, ''), nullif(directory_users.display_name, ''), directory_users.user_name),
			       directory_users.active
			FROM directory_members
			JOIN directory_users ON directory_users.id = directory_members.member
			LEFT JOIN users ON users.id = directory_users.user_id
			WHERE directory_members.group_id = $1::uuid AND NOT directory_users.placeholder AND directory_users.deleted_at IS NULL
		) AS member (id, name, active)
		ORDER BY lower(name) COLLATE "C", id COLLATE "C" LIMIT $2`

	// unusedGroups reads those of some names that are no group anyone has.
	unusedGroups = `
		SELECT wanted FROM unnest($1::text[]) AS wanted
		WHERE wanted NOT IN (` + provisionedNames + `)
		  AND NOT EXISTS (SELECT 1 FROM users WHERE users.groups @> ARRAY[wanted])
		ORDER BY wanted`
)

func scanGroup(found pgx.CollectableRow) (v1alpha1.Group, error) {
	group := v1alpha1.Group{UsedBy: []string{}}

	scanErr := found.Scan(&group.ID, &group.ExternalID, &group.Name, &group.Source, &group.Members, &group.LastSync)

	return group, scanErr
}

// Groups implements store.Reader.
func (database *Database) Groups(ctx context.Context) ([]v1alpha1.Group, humane.Error) {
	rows, queryErr := database.pool.Query(ctx, groupsList)
	if queryErr != nil {
		return nil, humane.Wrap(queryErr, "The groups could not be read.", advice)
	}

	groups, collectErr := pgx.CollectRows(rows, scanGroup)
	if collectErr != nil {
		return nil, humane.Wrap(collectErr, "The groups could not be read.", advice)
	}

	return groups, nil
}

// Group implements store.Reader.
func (database *Database) Group(ctx context.Context, identifier string) (v1alpha1.GroupDetail, humane.Error) {
	var detail v1alpha1.GroupDetail

	readErr := pgx.BeginTxFunc(ctx, database.pool, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead}, func(transaction pgx.Tx) error {
		group, groupErr := findGroup(ctx, transaction, identifier)
		if groupErr != nil {
			return groupErr
		}

		people, peopleErr := peopleOf(ctx, transaction, group)
		detail = v1alpha1.GroupDetail{Group: group, People: people}

		return peopleErr
	})
	if errors.Is(readErr, pgx.ErrNoRows) {
		return v1alpha1.GroupDetail{}, notFound("There is no such group.", "Check the ID or the name. `GET /api/v1/groups` lists every group.")
	}

	if readErr != nil {
		return v1alpha1.GroupDetail{}, humane.Wrap(readErr, "The group could not be read.", advice)
	}

	return detail, nil
}

// findGroup looks for a provisioned group first, by the gateway's ID, the
// identity provider's ID and then the name, and for a group of tokens after
// that. The prefix of a token group's ID skips the first part.
func findGroup(ctx context.Context, transaction pgx.Tx, identifier string) (v1alpha1.Group, error) {
	name, fromToken := strings.CutPrefix(identifier, tokenPrefix)

	if !fromToken {
		rows, queryErr := transaction.Query(ctx, selectGroups+groupByAnyName, identifier)
		if queryErr != nil {
			return v1alpha1.Group{}, queryErr
		}

		group, readErr := pgx.CollectExactlyOneRow(rows, scanGroup)
		if !errors.Is(readErr, pgx.ErrNoRows) {
			return group, readErr
		}
	}

	rows, queryErr := transaction.Query(ctx, selectRoleGroups+roleGroupByName, name)
	if queryErr != nil {
		return v1alpha1.Group{}, queryErr
	}

	return pgx.CollectExactlyOneRow(rows, scanGroup)
}

// peopleOf returns the members of a group, sorted by name.
func peopleOf(ctx context.Context, transaction pgx.Tx, group v1alpha1.Group) ([]v1alpha1.GroupMember, error) {
	query, argument := rolePeople, group.Name
	if group.Source == v1alpha1.GroupSourceSCIM {
		query, argument = provisionedPeople, group.ID
	}

	rows, queryErr := transaction.Query(ctx, query, argument, maxPeople)
	if queryErr != nil {
		return nil, queryErr
	}

	return pgx.CollectRows(rows, pgx.RowToStructByPos[v1alpha1.GroupMember])
}

// UnusedGroups implements store.Reader.
func (database *Database) UnusedGroups(ctx context.Context, names []string) ([]string, humane.Error) {
	rows, queryErr := database.pool.Query(ctx, unusedGroups, names)
	if queryErr != nil {
		return nil, humane.Wrap(queryErr, "The names of the groups could not be compared.", advice)
	}

	unused, collectErr := pgx.CollectRows(rows, pgx.RowTo[string])
	if collectErr != nil {
		return nil, humane.Wrap(collectErr, "The names of the groups could not be compared.", advice)
	}

	return unused, nil
}

// Record implements store.Writer.
func (database *Database) Record(ctx context.Context, entry v1alpha1.AuditEntry) humane.Error {
	return database.RecordDirectoryAccess(ctx, entry)
}

// RecordDirectoryAccess implements store.Directory.
func (database *Database) RecordDirectoryAccess(ctx context.Context, entry v1alpha1.AuditEntry) humane.Error {
	recordErr := database.transact(ctx, func(transaction pgx.Tx) error { return audit(ctx, transaction, entry) })
	if recordErr != nil {
		return humane.Wrap(recordErr, "The entry of the audit log could not be stored.", advice)
	}

	return nil
}
