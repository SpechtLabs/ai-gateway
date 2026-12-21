package postgres

import (
	"context"
	"fmt"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
)

// StoredID lets tests find the events they stored under a readable name.
var StoredID = storedID

// Prepare creates the partitions that events of the given times need.
func (database *Database) Prepare(ctx context.Context, times []time.Time) error {
	for _, split := range []series{eventSeries, hourlySeries, dailySeries} {
		if ensureErr := database.ensure(ctx, split, times); ensureErr != nil {
			return ensureErr
		}
	}

	return nil
}

// Percentile counts the waits in the slots of health_minutes and reads a
// percentile from them.
func Percentile(millis []int64, share float64) int64 {
	var counted waits
	for _, wait := range millis {
		counted.add(wait, 1)
	}

	return counted.percentile(share)
}

// Question is one of the statements about people and groups, for the test
// that reads their plans.
type Question struct {
	Name      string
	SQL       string
	Arguments []any //nolint:golint-sl,nolintlint // pgx takes parameters of any type.
}

// PeopleQuestions returns what the admin API asks about people and groups,
// built from the same parts as the methods that ask it. unlinked is the ID
// of a provisioned user who never sent a request.
func PeopleQuestions(now time.Time, unlinked string) []Question {
	since := now.Add(-estimatedFor)
	page := fmt.Sprintf(` ORDER BY lower(name) COLLATE "C", id COLLATE "C" LIMIT %d`, pageSize+1)

	return []Question{
		{Name: "a page of users", SQL: fmt.Sprintf(selectPeople, "true", "true", page), Arguments: []any{since}},
		{Name: "a search for users", Arguments: []any{since, "person12"},
			SQL: fmt.Sprintf(selectPeople, "true", "true", `WHERE strpos(lower(id || ' ' || name || ' ' || user_name || ' ' || external_id || ' ' || email), lower($2)) > 0`+page)},
		{Name: "one user who sent a request", SQL: fmt.Sprintf(selectPeople, `users.id = $2`, `false`, ""), Arguments: []any{since, "entra:object-3077"}},
		{Name: "one user who never did", Arguments: []any{since, unlinked},
			SQL: fmt.Sprintf(selectPeople, `users.id = (SELECT user_id FROM directory_users WHERE id = $2::uuid AND user_id <> '' AND NOT placeholder)`, `id = $2::uuid`, "")},
		{Name: "every group", SQL: groupsList},
		{Name: "one provisioned group", SQL: selectGroups + groupByAnyName, Arguments: []any{"Group 7"}},
		{Name: "one group of tokens", SQL: selectRoleGroups + roleGroupByName, Arguments: []any{"role.7"}},
		{Name: "the people of a provisioned group", SQL: provisionedPeople, Arguments: []any{unlinked, maxPeople}},
		{Name: "the people of a group of tokens", SQL: rolePeople, Arguments: []any{"role.7", maxPeople}},
		{Name: "names nobody has", SQL: unusedGroups, Arguments: []any{[]string{"Group 3", "role.2", "sales", "group-object-9", "another"}}},
		{Name: "link by external ID", SQL: links()[0], Arguments: []any{"entra:"}},
		{Name: "link by ID as user name", SQL: links()[1], Arguments: []any{"entra:"}},
		{Name: "link by sign-in name", SQL: links()[2], Arguments: []any{"entra:"}},
		{Name: "link by email", SQL: links()[3], Arguments: []any{"entra:"}},
	}
}

// Unreachable is how a failed connection is explained.
func Unreachable(cause error) humane.Error {
	return unreachable(cause)
}
