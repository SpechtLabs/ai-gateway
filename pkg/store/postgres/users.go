package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/store"
)

// estimatedFor is how far back estimated requests count.
const estimatedFor = 7 * 24 * time.Hour

// selectUser takes the start of those days as its first parameter.
const selectUser = `
	SELECT users.id, users.name, users.groups, users.first_seen, users.last_seen,
	       blocks.user_id IS NOT NULL, coalesce(blocks.reason, ''),
	       (SELECT count(*) FROM usage_events
	        WHERE usage_events.user_id = users.id AND kind = 'estimated' AND started_at >= $1)
	FROM users LEFT JOIN blocks ON blocks.user_id = users.id `

func scanUser(found pgx.CollectableRow) (v1alpha1.User, error) {
	var user v1alpha1.User

	scanErr := found.Scan(&user.ID, &user.Name, &user.Groups, &user.FirstSeen, &user.LastSeen, &user.Blocked, &user.BlockReason, &user.EstimatedRequests)

	return user, scanErr
}

// Users implements store.Reader.
func (database *Database) Users(ctx context.Context, filter store.UserFilter) (v1alpha1.UserList, humane.Error) {
	after, pageErr := decodePage(filter.Page, 2)
	if pageErr != nil {
		return v1alpha1.UserList{}, pageErr
	}

	where := &conditions{arguments: []any{filter.Now.Add(-estimatedFor)}}

	if filter.Text != "" {
		where.addAny(`strpos(lower(users.id || ' ' || users.name), lower(%s)) > 0`, []string{filter.Text})
	}

	if after != nil {
		where.add(`(lower(users.name) COLLATE "C", users.id COLLATE "C") > (lower(%s) COLLATE "C", %s)`, after[0], after[1])
	}

	rows, queryErr := database.pool.Query(ctx, selectUser+where.sql()+
		fmt.Sprintf(` ORDER BY lower(users.name) COLLATE "C", users.id COLLATE "C" LIMIT %d`, pageSize+1), where.arguments...)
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

// User implements store.Reader.
func (database *Database) User(ctx context.Context, identifier string, now time.Time) (v1alpha1.User, humane.Error) {
	rows, queryErr := database.pool.Query(ctx, selectUser+`WHERE users.id = $2`, now.Add(-estimatedFor), identifier)
	if queryErr != nil {
		return v1alpha1.User{}, humane.Wrap(queryErr, "The user could not be read.", advice)
	}

	user, readErr := pgx.CollectExactlyOneRow(rows, scanUser)
	if errors.Is(readErr, pgx.ErrNoRows) {
		return v1alpha1.User{}, notFound("There is no such user.", "Check the ID. The gateway only knows people who sent a request.")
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
