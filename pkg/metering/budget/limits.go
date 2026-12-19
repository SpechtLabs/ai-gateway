package budget

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"slices"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/identity"
)

// Limits are the limits of single users, from the limits file.
type Limits struct {
	byUser map[string]map[string]config.Limit
}

// Users returns the names in the file, sorted.
func (limits *Limits) Users() []string {
	names := make([]string, 0, len(limits.byUser))
	for name := range limits.byUser {
		names = append(names, name)
	}

	slices.Sort(names)

	return names
}

func (limits *Limits) get(principal identity.Principal, budget string) (config.Limit, bool) {
	_, short, _ := strings.Cut(principal.ID, ":")

	for _, name := range []string{principal.ID, short, strings.ToLower(principal.Name)} {
		if limit, exists := limits.byUser[name][budget]; exists && name != "" {
			return limit, true
		}
	}

	return config.Limit{}, false
}

// ParseLimits reads the limits file: a header `user,budget,limit` and one row
// per user and budget. One wrong row makes the whole file invalid, so that
// it is never half applied.
func ParseLimits(content []byte, budgets []config.Budget) (*Limits, humane.Error) {
	reader := csv.NewReader(bytes.NewReader(content))
	reader.Comment = '#'
	reader.TrimLeadingSpace = true
	reader.FieldsPerRecord = 3

	rows, readErr := reader.ReadAll()
	if readErr != nil {
		return nil, humane.Wrap(readErr, "The limits file is not valid CSV.", "Write rows such as `user@example.com,weekly,500`.")
	}

	if len(rows) == 0 || !slices.Equal(rows[0], []string{"user", "budget", "limit"}) {
		return nil, humane.New("The limits file has no header.", "Start it with `user,budget,limit`.")
	}

	limits := &Limits{byUser: map[string]map[string]config.Limit{}}

	for index, row := range rows[1:] {
		if rowErr := limits.add(row, budgets); rowErr != nil {
			return nil, humane.Wrap(rowErr, fmt.Sprintf("Entry %d of the limits file is wrong.", index+1), rowErr.Advice()...)
		}
	}

	return limits, nil
}

func (limits *Limits) add(row []string, budgets []config.Budget) humane.Error {
	user, name := row[0], row[1]
	if strings.Contains(user, "@") {
		user = strings.ToLower(user)
	}

	position := slices.IndexFunc(budgets, func(budget config.Budget) bool { return budget.Name == name })
	if user == "" || position < 0 {
		return humane.New(fmt.Sprintf("There is no budget %q, or the user is empty.", name), "Use a name from `budgets`.")
	}

	if slices.ContainsFunc(budgets[position].Limits, func(limit config.BudgetLimit) bool { return strings.EqualFold(limit.User, user) }) {
		return humane.New(fmt.Sprintf("The budget %q of this user is also limited in the configuration.", name), "Keep one of the two.")
	}

	if _, exists := limits.byUser[user][name]; exists {
		return humane.New(fmt.Sprintf("The budget %q of this user is limited twice.", name), "Keep one row.")
	}

	limit, limitErr := config.ParseLimit(row[2])
	if limitErr != nil {
		return limitErr
	}

	if limits.byUser[user] == nil {
		limits.byUser[user] = map[string]config.Limit{}
	}

	limits.byUser[user][name] = limit

	return nil
}
