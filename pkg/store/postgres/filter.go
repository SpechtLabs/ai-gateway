package postgres

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"strconv"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/store"
	"github.com/spechtlabs/ai-gateway/pkg/store/filter"
)

// pageSize is the length of a page.
const pageSize = 50

// The columns several tables have.
const (
	userColumn   = "user_id"
	clientColumn = "client"
)

// notFound and invalid hide the typed errors behind the interface, so that
// nobody returns a typed nil.
func notFound(message string, advice ...string) humane.Error {
	return store.NotFound(message, advice...)
}

func invalid(message string, advice ...string) humane.Error {
	return store.Invalid(message, advice...)
}

// conditions collects what has to be true of a row. The conditions are
// constants of this package. Values only ever become parameters.
type conditions struct {
	parts     []string
	arguments []any //nolint:golint-sl,nolintlint // pgx takes parameters of any type.
}

// add takes a condition with a %s for every value.
func (where *conditions) add(condition string, values ...any) {
	where.parts = append(where.parts, where.bind(condition, values...))
}

func (where *conditions) bind(condition string, values ...any) string {
	placeholders := make([]any, len(values))
	for index, value := range values {
		where.arguments = append(where.arguments, value)
		placeholders[index] = "$" + strconv.Itoa(len(where.arguments))
	}

	return fmt.Sprintf(condition, placeholders...)
}

func (where *conditions) sql() string {
	if len(where.parts) == 0 {
		return ""
	}

	return "WHERE " + strings.Join(where.parts, " AND ")
}

// addFilter adds what people typed. Its values join the parameters.
func (where *conditions) addFilter(typed filter.Filter, columns filter.Columns) humane.Error {
	condition, arguments, sqlErr := typed.SQL(columns, where.arguments)
	if sqlErr != nil {
		return invalid(sqlErr.Error(), sqlErr.Advice()...)
	}

	where.arguments = arguments

	if condition != "" {
		where.parts = append(where.parts, condition)
	}

	return nil
}

// addRange limits the time a row starts at.
func (where *conditions) addRange(column string, scope store.Scope) {
	if !scope.From.IsZero() {
		where.add(column+" >= %s", scope.From)
	}

	if !scope.To.IsZero() {
		where.add(column+" < %s", scope.To)
	}
}

// eventConditions are for questions about single requests.
func eventConditions(scope store.Scope) (*conditions, humane.Error) {
	where := &conditions{}

	if scope.User != "" {
		where.add("user_id = %s", scope.User)
	}

	where.addRange("started_at", scope)

	return where, where.addFilter(scope.Filter, filter.RequestColumns(""))
}

// sessionConditions compares the totals of a session. A filter that names
// something of a single request holds for a session if one of its requests
// satisfies all of it.
func sessionConditions(scope store.Scope) (*conditions, humane.Error) {
	where := &conditions{}

	if scope.User != "" {
		where.add("session.user_id = %s", scope.User)
	}

	where.addRange("session.started_at", scope)

	columns := filter.SessionColumns()
	if scope.Filter.Only(columns) {
		return where, where.addFilter(scope.Filter, columns)
	}

	// The names both have mean the request here.
	maps.Copy(columns, filter.RequestColumns("event."))

	if filterErr := where.addFilter(scope.Filter, columns); filterErr != nil {
		return nil, filterErr
	}

	last := len(where.parts) - 1
	where.parts[last] = fmt.Sprintf(ofSession, where.parts[last])

	return where, nil
}

// encodePage writes the last row of a page into a token.
func encodePage(values ...string) string {
	encoded, encodeErr := json.Marshal(values)
	if encodeErr != nil {
		return "" // Strings can always be encoded.
	}

	return base64.RawURLEncoding.EncodeToString(encoded)
}

// decodePage returns nothing for the first page.
func decodePage(page string, count int) ([]string, humane.Error) {
	if page == "" {
		return nil, nil
	}

	var values []string

	decoded, decodeErr := base64.RawURLEncoding.DecodeString(page)
	if decodeErr != nil || json.Unmarshal(decoded, &values) != nil || len(values) != count {
		return nil, invalidPage()
	}

	return values, nil
}

func invalidPage() humane.Error {
	return invalid("The page token isn't valid.", "Use `nextPage` of the previous answer, or start without one.")
}

// hourColumns are the properties the hourly totals can answer.
func hourColumns() filter.Columns {
	return filter.HourlyColumns()
}
