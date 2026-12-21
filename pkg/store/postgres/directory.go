package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/id"
	"github.com/spechtlabs/ai-gateway/pkg/identity/directory"
	"github.com/spechtlabs/ai-gateway/pkg/store"
)

const (
	// directoryPage and maxDirectoryPage bound a list of users or groups.
	directoryPage    = 100
	maxDirectoryPage = 500

	// uniqueViolation is what Postgres answers when two rows would have the
	// same key.
	uniqueViolation = "23505"

	selectDirectoryUser = `
		SELECT id::text, external_id, user_name, email, display_name, active, user_id, resource, created_at, changed_at
		FROM directory_users `

	// visible leaves out what isn't a user for the identity provider.
	visible = `deleted_at IS NULL AND NOT placeholder`

	selectDirectoryGroup = `
		SELECT id::text, external_id, display_name, resource, created_at, changed_at,
		       (SELECT count(*) FROM directory_members WHERE group_id = directory_groups.id)
		FROM directory_groups `
)

var _ store.Directory = (*Database)(nil)

func scanDirectoryUser(found pgx.CollectableRow) (store.DirectoryUser, error) {
	var user store.DirectoryUser

	scanErr := found.Scan(&user.ID, &user.ExternalID, &user.UserName, &user.Email, &user.DisplayName, &user.Active, &user.Linked, &user.Resource,
		&user.Created, &user.Changed)

	return user, scanErr
}

func scanDirectoryGroup(found pgx.CollectableRow) (store.DirectoryGroup, error) {
	var group store.DirectoryGroup

	scanErr := found.Scan(&group.ID, &group.ExternalID, &group.DisplayName, &group.Resource, &group.Created, &group.Changed, &group.MemberCount)

	return group, scanErr
}

// noSuch is the answer to an ID that names nothing. An ID that isn't a UUID
// names nothing either, and Postgres must not be asked about it.
func noSuch(kind string) humane.Error {
	return notFound(fmt.Sprintf("There is no such %s.", kind), "Check the ID. A deleted one doesn't come back under its old ID.")
}

func taken(kind string, cause error) humane.Error {
	failure, isPostgres := errors.AsType[*pgconn.PgError](cause)
	if !isPostgres || failure.Code != uniqueViolation {
		return nil
	}

	return store.Conflict(fmt.Sprintf("There is a %s with this name or external ID already.", kind), "Change the one that exists instead of creating it again.")
}

// directoryProblem keeps the errors callers tell apart and wraps the rest.
func directoryProblem(cause error, kind, message string) humane.Error {
	if cause == nil {
		return nil
	}

	if known, isHumane := errors.AsType[humane.Error](cause); isHumane {
		return known
	}

	if conflict := taken(kind, cause); conflict != nil {
		return conflict
	}

	return humane.Wrap(cause, message, advice)
}

// CreateDirectoryUser implements store.Directory.
func (database *Database) CreateDirectoryUser(ctx context.Context, user store.DirectoryUser, entry v1alpha1.AuditEntry) (store.DirectoryUser, humane.Error) {
	var created store.DirectoryUser

	createErr := database.transact(ctx, func(transaction pgx.Tx) error {
		taken, takeErr := takeOver(ctx, transaction, user)
		if takeErr != nil {
			return takeErr
		}

		user.ID = taken

		if absorbErr := absorb(ctx, transaction, user); absorbErr != nil {
			return absorbErr
		}

		var insertErr error
		if created, insertErr = insertUser(ctx, transaction, user, entry.At); insertErr != nil {
			return insertErr
		}

		entry.Target = created.ID

		return audit(ctx, transaction, entry)
	})

	return created, directoryProblem(createErr, "user", "The user could not be stored.")
}

// insertUser stores a new user, in the row of the one it takes over if there
// is one. Only the same external ID says that this is the same person. With
// another one, a name went to somebody new, who must not have the account of
// the one before.
func insertUser(ctx context.Context, transaction pgx.Tx, user store.DirectoryUser, now time.Time) (store.DirectoryUser, error) {
	rows, queryErr := transaction.Query(ctx, `
		INSERT INTO directory_users (id, created_at, changed_at, active, external_id, user_name, email, display_name, resource)
		VALUES ($1, $2, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (id) DO UPDATE SET
			created_at = excluded.created_at, changed_at = excluded.changed_at, deleted_at = NULL, placeholder = false,
			active = excluded.active,
			user_id = CASE WHEN directory_users.external_id <> '' AND directory_users.external_id = excluded.external_id THEN directory_users.user_id ELSE '' END,
			external_id = excluded.external_id, user_name = excluded.user_name, email = excluded.email,
			display_name = excluded.display_name, resource = excluded.resource
		RETURNING id::text, external_id, user_name, email, display_name, active, user_id, resource, created_at, changed_at`,
		user.ID, now, user.Active, user.ExternalID, user.UserName, user.Email, user.DisplayName, user.Resource)
	if queryErr != nil {
		return store.DirectoryUser{}, queryErr
	}

	return pgx.CollectExactlyOneRow(rows, scanDirectoryUser)
}

// takeOver returns the ID a new user gets. A placeholder is in groups
// already, and a deleted user may have their ID in the identity provider's
// memory: the first of them becomes this user, and absorb removes the
// others. A user who exists is a conflict.
func takeOver(ctx context.Context, transaction pgx.Tx, user store.DirectoryUser) (string, error) {
	rows, queryErr := transaction.Query(ctx, `
		SELECT id::text, deleted_at IS NULL AND NOT placeholder FROM directory_users
		WHERE lower(user_name) = lower($1) OR (external_id <> '' AND external_id = $2)
		ORDER BY placeholder DESC, id FOR UPDATE`, user.UserName, user.ExternalID)
	if queryErr != nil {
		return "", queryErr
	}

	var (
		found string
		live  bool
		taken string
	)

	_, readErr := pgx.ForEachRow(rows, []any{&found, &live}, func() error {
		if live {
			return store.Conflict("There is a user with this name or external ID already.", "Change the one that exists instead of creating it again.")
		}

		if taken == "" {
			taken = found
		}

		return nil
	})
	if readErr != nil {
		return "", readErr
	}

	if taken == "" {
		taken = id.New()
	}

	return taken, nil
}

// absorb removes the deleted users and placeholders that have the user name
// or the external ID of a user, and gives the user their memberships. Two
// rows with one name can't exist, and the name now belongs to this user.
func absorb(ctx context.Context, transaction pgx.Tx, user store.DirectoryUser) error {
	const others = `id <> $1 AND (deleted_at IS NOT NULL OR placeholder) AND (lower(user_name) = lower($2) OR (external_id <> '' AND external_id = $3))`

	// The row of the user may not exist yet, and a membership needs it.
	if _, moveErr := transaction.Exec(ctx, `
		WITH moved AS (
			DELETE FROM directory_members WHERE member IN (SELECT id FROM directory_users WHERE `+others+`)
			RETURNING group_id, added_at)
		INSERT INTO directory_members (group_id, member, added_at)
		SELECT DISTINCT ON (group_id) group_id, $1, added_at FROM moved WHERE EXISTS (SELECT FROM directory_users WHERE id = $1)
		ON CONFLICT DO NOTHING`, user.ID, user.UserName, user.ExternalID); moveErr != nil {
		return moveErr
	}

	_, deleteErr := transaction.Exec(ctx, `DELETE FROM directory_users WHERE `+others, user.ID, user.UserName, user.ExternalID)

	return deleteErr
}

// DirectoryUser implements store.Directory.
func (database *Database) DirectoryUser(ctx context.Context, identifier string) (store.DirectoryUser, humane.Error) {
	if uuid.Validate(identifier) != nil {
		return store.DirectoryUser{}, noSuch("user")
	}

	rows, queryErr := database.pool.Query(ctx, selectDirectoryUser+`WHERE id = $1 AND `+visible, identifier)
	if queryErr != nil {
		return store.DirectoryUser{}, humane.Wrap(queryErr, "The user could not be read.", advice)
	}

	user, readErr := pgx.CollectExactlyOneRow(rows, scanDirectoryUser)
	if errors.Is(readErr, pgx.ErrNoRows) {
		return store.DirectoryUser{}, noSuch("user")
	}

	if readErr != nil {
		return store.DirectoryUser{}, humane.Wrap(readErr, "The user could not be read.", advice)
	}

	return user, nil
}

// window returns the OFFSET and LIMIT of a filter.
func window(filter store.DirectoryFilter) (int, int) {
	count := filter.Count
	if count <= 0 {
		count = directoryPage
	}

	return max(filter.Start-1, 0), min(count, maxDirectoryPage)
}

// DirectoryUsers implements store.Directory.
func (database *Database) DirectoryUsers(ctx context.Context, filter store.DirectoryFilter) ([]store.DirectoryUser, int, humane.Error) {
	where := &conditions{}
	where.parts = append(where.parts, visible)

	if filter.ID != "" {
		if uuid.Validate(filter.ID) != nil {
			return nil, 0, nil
		}

		where.add(`id = %s`, filter.ID)
	}

	if filter.ExternalID != "" {
		where.add(`external_id = %s`, filter.ExternalID)
	}

	if filter.Name != "" {
		where.add(`lower(user_name) = lower(%s)`, filter.Name)
	}

	if filter.Email != "" {
		where.add(`email <> '' AND lower(email) = lower(%s)`, filter.Email)
	}

	var total int

	if countErr := database.pool.QueryRow(ctx, `SELECT count(*) FROM directory_users `+where.sql(), where.arguments...).Scan(&total); countErr != nil {
		return nil, 0, humane.Wrap(countErr, "The users could not be counted.", advice)
	}

	offset, limit := window(filter)

	rows, queryErr := database.pool.Query(ctx, selectDirectoryUser+where.sql()+fmt.Sprintf(` ORDER BY id OFFSET %d LIMIT %d`, offset, limit), where.arguments...)
	if queryErr != nil {
		return nil, 0, humane.Wrap(queryErr, "The users could not be read.", advice)
	}

	users, collectErr := pgx.CollectRows(rows, scanDirectoryUser)
	if collectErr != nil {
		return nil, 0, humane.Wrap(collectErr, "The users could not be read.", advice)
	}

	return users, total, nil
}

// ChangeDirectoryUser implements store.Directory.
func (database *Database) ChangeDirectoryUser(ctx context.Context, identifier string,
	change func(store.DirectoryUser) (store.DirectoryUser, *v1alpha1.AuditEntry, humane.Error),
) (store.DirectoryUser, humane.Error) {
	if uuid.Validate(identifier) != nil {
		return store.DirectoryUser{}, noSuch("user")
	}

	var changed store.DirectoryUser

	changeErr := database.transact(ctx, func(transaction pgx.Tx) error {
		before, readErr := lockedUser(ctx, transaction, identifier)
		if readErr != nil {
			return readErr
		}

		after, entry, problem := change(before)
		if problem != nil {
			return problem
		}

		if changed = before; entry == nil {
			return nil
		}

		after.ID = before.ID

		if changed, readErr = replaceUser(ctx, transaction, after, entry.At); readErr != nil {
			return readErr
		}

		return audit(ctx, transaction, *entry)
	})

	return changed, directoryProblem(changeErr, "user", "The user could not be changed.")
}

// lockedUser reads a user that nobody else may change until the transaction
// ends.
func lockedUser(ctx context.Context, transaction pgx.Tx, identifier string) (store.DirectoryUser, error) {
	rows, queryErr := transaction.Query(ctx, selectDirectoryUser+`WHERE id = $1 AND `+visible+` FOR UPDATE`, identifier)
	if queryErr != nil {
		return store.DirectoryUser{}, queryErr
	}

	found, readErr := pgx.CollectExactlyOneRow(rows, scanDirectoryUser)
	if errors.Is(readErr, pgx.ErrNoRows) {
		return store.DirectoryUser{}, noSuch("user")
	}

	return found, readErr
}

// replaceUser stores what a user became. A rename keeps the link: it is still
// the same user of the identity provider.
func replaceUser(ctx context.Context, transaction pgx.Tx, after store.DirectoryUser, now time.Time) (store.DirectoryUser, error) {
	if absorbErr := absorb(ctx, transaction, after); absorbErr != nil {
		return store.DirectoryUser{}, absorbErr
	}

	rows, queryErr := transaction.Query(ctx, `
		UPDATE directory_users SET changed_at = $2, active = $3, external_id = $4, user_name = $5, email = $6, display_name = $7, resource = $8
		WHERE id = $1
		RETURNING id::text, external_id, user_name, email, display_name, active, user_id, resource, created_at, changed_at`,
		after.ID, now, after.Active, after.ExternalID, after.UserName, after.Email, after.DisplayName, after.Resource)
	if queryErr != nil {
		return store.DirectoryUser{}, queryErr
	}

	return pgx.CollectExactlyOneRow(rows, scanDirectoryUser)
}

// DeleteDirectoryUser implements store.Directory.
func (database *Database) DeleteDirectoryUser(ctx context.Context, identifier string, entry v1alpha1.AuditEntry) humane.Error {
	if uuid.Validate(identifier) != nil {
		return noSuch("user")
	}

	deleteErr := database.transact(ctx, func(transaction pgx.Tx) error {
		marked, markErr := transaction.Exec(ctx, `UPDATE directory_users SET deleted_at = $2, changed_at = $2 WHERE id = $1 AND `+visible, identifier, entry.At)
		if markErr != nil {
			return markErr
		}

		if marked.RowsAffected() == 0 {
			return noSuch("user")
		}

		if _, leaveErr := transaction.Exec(ctx, `DELETE FROM directory_members WHERE member = $1`, identifier); leaveErr != nil {
			return leaveErr
		}

		return audit(ctx, transaction, entry)
	})

	return directoryProblem(deleteErr, "user", "The user could not be deleted.")
}

// CreateDirectoryGroup implements store.Directory.
func (database *Database) CreateDirectoryGroup(ctx context.Context, group store.DirectoryGroup, members store.MemberChange, entry v1alpha1.AuditEntry) (store.DirectoryGroup, humane.Error) {
	var created store.DirectoryGroup

	createErr := database.transact(ctx, func(transaction pgx.Tx) error {
		rows, queryErr := transaction.Query(ctx, `
			INSERT INTO directory_groups (id, created_at, changed_at, external_id, display_name, resource) VALUES ($1, $2, $2, $3, $4, $5)
			RETURNING id::text, external_id, display_name, resource, created_at, changed_at, 0`,
			id.New(), entry.At, group.ExternalID, group.DisplayName, group.Resource)
		if queryErr != nil {
			return queryErr
		}

		var collectErr error
		if created, collectErr = pgx.CollectExactlyOneRow(rows, scanDirectoryGroup); collectErr != nil {
			return collectErr
		}

		if !members.Empty() {
			if created, collectErr = replaceGroup(ctx, transaction, created, members, entry.At); collectErr != nil {
				return collectErr
			}
		}

		entry.Target = created.ID

		return audit(ctx, transaction, entry)
	})

	return created, directoryProblem(createErr, "group", "The group could not be stored.")
}

// DirectoryGroup implements store.Directory.
func (database *Database) DirectoryGroup(ctx context.Context, identifier string, members bool) (store.DirectoryGroup, humane.Error) {
	groups, _, groupsErr := database.DirectoryGroups(ctx, store.DirectoryFilter{ID: identifier}, members)
	if groupsErr != nil {
		return store.DirectoryGroup{}, groupsErr
	}

	if len(groups) == 0 {
		return store.DirectoryGroup{}, noSuch("group")
	}

	return groups[0], nil
}

// DirectoryGroups implements store.Directory.
func (database *Database) DirectoryGroups(ctx context.Context, filter store.DirectoryFilter, members bool) ([]store.DirectoryGroup, int, humane.Error) {
	where := &conditions{}

	if filter.ID != "" {
		if uuid.Validate(filter.ID) != nil {
			return nil, 0, nil
		}

		where.add(`id = %s`, filter.ID)
	}

	if filter.ExternalID != "" {
		where.add(`external_id = %s`, filter.ExternalID)
	}

	if filter.Name != "" {
		where.add(`lower(display_name) = lower(%s)`, filter.Name)
	}

	var total int

	if countErr := database.pool.QueryRow(ctx, `SELECT count(*) FROM directory_groups `+where.sql(), where.arguments...).Scan(&total); countErr != nil {
		return nil, 0, humane.Wrap(countErr, "The groups could not be counted.", advice)
	}

	offset, limit := window(filter)

	rows, queryErr := database.pool.Query(ctx, selectDirectoryGroup+where.sql()+fmt.Sprintf(` ORDER BY id OFFSET %d LIMIT %d`, offset, limit), where.arguments...)
	if queryErr != nil {
		return nil, 0, humane.Wrap(queryErr, "The groups could not be read.", advice)
	}

	groups, collectErr := pgx.CollectRows(rows, scanDirectoryGroup)
	if collectErr != nil {
		return nil, 0, humane.Wrap(collectErr, "The groups could not be read.", advice)
	}

	for place := range groups {
		if !members {
			break
		}

		found, membersErr := membersOf(ctx, database.pool, groups[place].ID)
		if membersErr != nil {
			return nil, 0, humane.Wrap(membersErr, "The members of a group could not be read.", advice)
		}

		groups[place].Members = found
	}

	return groups, total, nil
}

// asker is a pool or a transaction.
type asker interface {
	Query(ctx context.Context, statement string, arguments ...any) (pgx.Rows, error) //nolint:golint-sl,nolintlint // The signature pgx has.
}

func membersOf(ctx context.Context, source asker, group string) ([]store.DirectoryMember, error) {
	rows, queryErr := source.Query(ctx, `
		SELECT directory_users.id::text, directory_users.user_name
		FROM directory_members JOIN directory_users ON directory_users.id = directory_members.member
		WHERE directory_members.group_id = $1 ORDER BY directory_users.id`, group)
	if queryErr != nil {
		return nil, queryErr
	}

	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (store.DirectoryMember, error) {
		var member store.DirectoryMember

		return member, row.Scan(&member.ID, &member.Name)
	})
}

// ChangeDirectoryGroup implements store.Directory.
func (database *Database) ChangeDirectoryGroup(ctx context.Context, identifier string,
	change func(store.DirectoryGroup) (store.DirectoryGroup, store.MemberChange, *v1alpha1.AuditEntry, humane.Error),
) (store.DirectoryGroup, humane.Error) {
	if uuid.Validate(identifier) != nil {
		return store.DirectoryGroup{}, noSuch("group")
	}

	var changed store.DirectoryGroup

	changeErr := database.transact(ctx, func(transaction pgx.Tx) error {
		before, readErr := lockedGroup(ctx, transaction, identifier)
		if readErr != nil {
			return readErr
		}

		after, members, entry, problem := change(before)
		if problem != nil {
			return problem
		}

		if changed = before; entry == nil {
			return nil
		}

		after.ID = before.ID

		if changed, readErr = replaceGroup(ctx, transaction, after, members, entry.At); readErr != nil {
			return readErr
		}

		return audit(ctx, transaction, *entry)
	})

	return changed, directoryProblem(changeErr, "group", "The group could not be changed.")
}

// lockedGroup reads a group that nobody else may change until the
// transaction ends.
func lockedGroup(ctx context.Context, transaction pgx.Tx, identifier string) (store.DirectoryGroup, error) {
	rows, queryErr := transaction.Query(ctx, selectDirectoryGroup+`WHERE id = $1 FOR UPDATE`, identifier)
	if queryErr != nil {
		return store.DirectoryGroup{}, queryErr
	}

	found, readErr := pgx.CollectExactlyOneRow(rows, scanDirectoryGroup)
	if errors.Is(readErr, pgx.ErrNoRows) {
		return store.DirectoryGroup{}, noSuch("group")
	}

	return found, readErr
}

// replaceGroup changes the members of a group and stores what it became.
func replaceGroup(ctx context.Context, transaction pgx.Tx, after store.DirectoryGroup, members store.MemberChange, now time.Time) (store.DirectoryGroup, error) {
	if memberErr := changeMembers(ctx, transaction, after.ID, members, now); memberErr != nil {
		return store.DirectoryGroup{}, memberErr
	}

	rows, queryErr := transaction.Query(ctx, `
		UPDATE directory_groups SET changed_at = $2, external_id = $3, display_name = $4, resource = $5 WHERE id = $1
		RETURNING id::text, external_id, display_name, resource, created_at, changed_at,
		          (SELECT count(*) FROM directory_members WHERE group_id = $1)`,
		after.ID, now, after.ExternalID, after.DisplayName, after.Resource)
	if queryErr != nil {
		return store.DirectoryGroup{}, queryErr
	}

	return pgx.CollectExactlyOneRow(rows, scanDirectoryGroup)
}

// changeMembers applies a change to one group. Everything in it can be
// repeated without a second effect.
func changeMembers(ctx context.Context, transaction pgx.Tx, group string, change store.MemberChange, now time.Time) error {
	if change.Replace {
		if _, clearErr := transaction.Exec(ctx, `DELETE FROM directory_members WHERE group_id = $1`, group); clearErr != nil {
			return clearErr
		}
	}

	// A member leaves by everything they can join by, see memberID.
	if len(change.Remove) > 0 {
		lowered := make([]string, 0, len(change.Remove))
		for _, member := range change.Remove {
			lowered = append(lowered, strings.ToLower(member))
		}

		if _, removeErr := transaction.Exec(ctx, `
			DELETE FROM directory_members USING directory_users
			WHERE directory_members.group_id = $1 AND directory_users.id = directory_members.member
			  AND (directory_users.id::text = ANY($3::text[]) OR directory_users.external_id = ANY($2::text[]) OR lower(directory_users.user_name) = ANY($3::text[]))`,
			group, change.Remove, lowered); removeErr != nil {
			return removeErr
		}
	}

	joining := make([]string, 0, len(change.Add))

	for _, member := range change.Add {
		known, knownErr := memberID(ctx, transaction, member, change.Strict, now)
		if knownErr != nil {
			return knownErr
		}

		joining = append(joining, known)
	}

	if len(joining) == 0 {
		return nil
	}

	_, addErr := transaction.Exec(ctx, `
		INSERT INTO directory_members (group_id, member, added_at) SELECT $1, joining, $3 FROM unnest($2::uuid[]) AS joining
		ON CONFLICT DO NOTHING`, group, joining, now)

	return addErr
}

// memberID returns the ID of the user a member value means: a user with
// that ID, or one whose external ID or user name it is. If there is none,
// it makes a placeholder, unless the change is strict.
func memberID(ctx context.Context, transaction pgx.Tx, member string, strict bool, now time.Time) (string, error) {
	var known string

	// A deleted user counts too. They stay deleted, and have the membership
	// when the identity provider creates them again.
	arguments := []any{member} //nolint:golint-sl,nolintlint // pgx takes parameters of any type.

	statement := `SELECT id::text FROM directory_users WHERE external_id = $1 OR lower(user_name) = lower($1) ORDER BY deleted_at IS NOT NULL, id LIMIT 1`
	if uuid.Validate(member) == nil {
		statement = `SELECT id::text FROM directory_users WHERE id = $2::uuid OR external_id = $1 OR lower(user_name) = lower($1)
			ORDER BY id <> $2::uuid, deleted_at IS NOT NULL, id LIMIT 1`
		arguments = append(arguments, member)
	}

	findErr := transaction.QueryRow(ctx, statement, arguments...).Scan(&known)
	if findErr == nil {
		return known, nil
	}

	if !errors.Is(findErr, pgx.ErrNoRows) {
		return "", findErr
	}

	if strict || strings.TrimSpace(member) == "" {
		return "", invalid(fmt.Sprintf("There is no user %q to add to the group.", member), "Create the user first.")
	}

	known = id.New()

	_, makeErr := transaction.Exec(ctx, `
		INSERT INTO directory_users (id, created_at, changed_at, placeholder, external_id, user_name) VALUES ($1, $2, $2, true, $3, $3)`, known, now, member)

	return known, makeErr
}

// DeleteDirectoryGroup implements store.Directory.
func (database *Database) DeleteDirectoryGroup(ctx context.Context, identifier string, entry v1alpha1.AuditEntry) humane.Error {
	if uuid.Validate(identifier) != nil {
		return noSuch("group")
	}

	deleteErr := database.transact(ctx, func(transaction pgx.Tx) error {
		deleted, execErr := transaction.Exec(ctx, `DELETE FROM directory_groups WHERE id = $1`, identifier)
		if execErr != nil {
			return execErr
		}

		if deleted.RowsAffected() == 0 {
			return noSuch("group")
		}

		return audit(ctx, transaction, entry)
	})

	return directoryProblem(deleteErr, "group", "The group could not be deleted.")
}

// objectID is a pattern of Postgres for a UUID with dashes, the form object
// IDs have. See directory.IsObjectID.
const objectID = `^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`

// differ is a condition: two texts are both object IDs, and not the same.
func differ(left, right string) string {
	return `(` + left + ` ~* '` + objectID + `' AND ` + right + ` ~* '` + objectID + `' AND lower(` + left + `) <> lower(` + right + `))`
}

// links are the ways a provisioned user and a user who sent requests are the
// same person, strongest first: the token's own ID is the external ID or the
// user name, and only then the sign-in name is the user name or the email. A
// name says nothing if the two have different object IDs. An email is the
// weakest claim: it links nobody whose sign-in name is a user name, or who is
// linked already, because a deleted user would come back as somebody else.
// Before all that, a link to somebody with another object ID ends: the user
// was given to a new person.
//
// $1 is the issuer with its colon. Each is an equality, so Postgres joins
// with a hash and not row by row. directory.Book finds a caller by the same
// rules.
func links() []string {
	const (
		own    = `substr(users.id, length($1) + 1)`
		unseen = `UPDATE directory_users SET user_id = users.id FROM users
			WHERE directory_users.user_id = '' AND directory_users.deleted_at IS NULL AND starts_with(users.id, $1) AND `
	)

	named := unseen + `users.name <> '' AND NOT ` + differ(own, `directory_users.external_id`) + ` AND NOT ` + differ(own, `directory_users.user_name`) + ` AND `

	return []string{
		`UPDATE directory_users SET user_id = '' WHERE starts_with(user_id, $1) AND ` + differ(`substr(user_id, length($1) + 1)`, `external_id`),
		unseen + `lower(` + own + `) = lower(directory_users.external_id)`,
		unseen + `lower(` + own + `) = lower(directory_users.user_name)`,
		named + `lower(users.name) = lower(directory_users.user_name)`,
		named + `directory_users.email <> '' AND lower(users.name) = lower(directory_users.email)
			AND NOT EXISTS (SELECT FROM directory_users AS other WHERE lower(other.user_name) = lower(users.name))
			AND NOT EXISTS (SELECT FROM directory_users AS other WHERE other.user_id = users.id)`,
	}
}

func link(ctx context.Context, transaction pgx.Tx, issuer string) error {
	for _, statement := range links() {
		if _, linkErr := transaction.Exec(ctx, statement, issuer+":"); linkErr != nil {
			return linkErr
		}
	}

	return nil
}

// LinkDirectory implements store.Directory.
func (database *Database) LinkDirectory(ctx context.Context, issuer string) humane.Error {
	linkErr := database.transact(ctx, func(transaction pgx.Tx) error { return link(ctx, transaction, issuer) })
	if linkErr != nil {
		return humane.Wrap(linkErr, "The provisioned users could not be matched to the people who sent requests.", advice)
	}

	return nil
}

// PublishedDirectory implements store.Directory.
func (database *Database) PublishedDirectory(ctx context.Context, issuer string) (directory.Document, humane.Error) {
	if linkErr := database.LinkDirectory(ctx, issuer); linkErr != nil {
		return directory.Document{}, linkErr
	}

	var document directory.Document

	// One view of all three tables. Otherwise a group that is created in
	// between has members here and isn't in the document.
	readErr := pgx.BeginTxFunc(ctx, database.pool, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead}, func(transaction pgx.Tx) error {
		places, groupsErr := publishedGroups(ctx, transaction, &document)
		if groupsErr != nil {
			return groupsErr
		}

		return publishedUsers(ctx, transaction, &document, places)
	})
	if readErr != nil {
		return directory.Document{}, humane.Wrap(readErr, "The directory could not be read.", advice)
	}

	return document, nil
}

// publishedGroups adds the groups to a document and returns where each is
// in it, by its own ID.
func publishedGroups(ctx context.Context, transaction pgx.Tx, document *directory.Document) (map[string]int, error) {
	rows, queryErr := transaction.Query(ctx, `SELECT id::text, external_id, display_name FROM directory_groups ORDER BY id`)
	if queryErr != nil {
		return nil, queryErr
	}

	var own, external, name string

	places := map[string]int{}

	_, groupsErr := pgx.ForEachRow(rows, []any{&own, &external, &name}, func() error {
		places[own] = len(document.Groups)

		if external == "" {
			external = own
		}

		document.Groups = append(document.Groups, directory.Group{ID: external, Name: name})

		return nil
	})

	return places, groupsErr
}

// publishedUsers adds the users to a document, each with the places of
// their groups.
func publishedUsers(ctx context.Context, transaction pgx.Tx, document *directory.Document, places map[string]int) error {
	rows, queryErr := transaction.Query(ctx, `
		SELECT external_id, user_id, user_name, email, NOT active, deleted_at IS NOT NULL,
		       ARRAY(SELECT group_id::text FROM directory_members WHERE member = directory_users.id ORDER BY group_id)
		FROM directory_users ORDER BY id`)
	if queryErr != nil {
		return queryErr
	}

	var (
		user   directory.User
		groups []string
	)

	_, usersErr := pgx.ForEachRow(rows, []any{&user.ExternalID, &user.Linked, &user.UserName, &user.Email, &user.Inactive, &user.Deleted, &groups}, func() error {
		entry := user
		entry.Groups = nil

		for _, group := range groups {
			// Without the check, somebody would be in the first group.
			if place, known := places[group]; known {
				entry.Groups = append(entry.Groups, place)
			}
		}

		document.Users = append(document.Users, entry)

		return nil
	})

	return usersErr
}
