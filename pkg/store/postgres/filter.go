package postgres

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/store"
	"github.com/spechtlabs/ai-gateway/pkg/store/query"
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

// addAny adds a condition that has to be true for one of the values.
func (where *conditions) addAny(condition string, values []string) {
	where.parts = append(where.parts, where.any(condition, values))
}

func (where *conditions) any(condition string, values []string) string {
	alternatives := make([]string, len(values))
	for index, value := range values {
		// Conditions on two columns use the same parameter twice.
		where.arguments = append(where.arguments, value)
		alternatives[index] = strings.ReplaceAll(condition, "%s", "$"+strconv.Itoa(len(where.arguments)))
	}

	return "(" + strings.Join(alternatives, " OR ") + ")"
}

func (where *conditions) sql() string {
	if len(where.parts) == 0 {
		return ""
	}

	return "WHERE " + strings.Join(where.parts, " AND ")
}

// The conditions on one column or two.
const (
	requestContains  = `strpos(lower(request_id), lower(%s)) > 0`
	sessionContains  = `strpos(lower(session), lower(%s)) > 0`
	userContains     = `strpos(lower(user_id), lower(%s)) > 0 OR strpos(lower(user_name), lower(%s)) > 0`
	modelContains    = `strpos(lower(model), lower(%s)) > 0 OR strpos(lower(requested_model), lower(%s)) > 0`
	upstreamContains = `strpos(lower(upstream), lower(%s)) > 0`
	clientContains   = `strpos(lower(client), lower(%s)) > 0`
	inGroup          = `EXISTS (SELECT 1 FROM unnest(groups) AS member WHERE lower(member) = lower(%s))`
)

// compare returns the condition for a number. The operator comes from a
// closed list.
func compare(column string, operator query.Operator) string {
	switch operator {
	case query.OperatorMore:
		return column + " > %s"
	case query.OperatorLess:
		return column + " < %s"
	case query.OperatorAtLeast:
		return column + " >= %s"
	default:
		return column + " <= %s"
	}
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

// addRequest adds a filter that always looks at one request. It reports
// whether the filter is of that kind.
func (where *conditions) addRequest(term query.Term) bool {
	switch term.Field {
	case query.FieldModel:
		where.addAny(modelContains, term.Any)
	case query.FieldUpstream:
		where.addAny(upstreamContains, term.Any)
	case query.FieldClient:
		where.addAny(clientContains, term.Any)
	case query.FieldGroup:
		where.addAny(inGroup, term.Any)
	case query.FieldStatus:
		where.addStatus(term.Any)
	default:
		return false
	}

	return true
}

func (where *conditions) addStatus(values []string) {
	alternatives := make([]string, len(values))

	for index, value := range values {
		switch value {
		case query.StatusError:
			alternatives[index] = "status >= 400"
		case query.StatusOK:
			alternatives[index] = "status < 400"
		default:
			alternatives[index] = where.bind("status::text = %s", value)
		}
	}

	where.parts = append(where.parts, "("+strings.Join(alternatives, " OR ")+")")
}

// eventConditions are for questions about single requests.
func eventConditions(scope store.Scope) *conditions {
	where := &conditions{}

	if scope.User != "" {
		where.add("user_id = %s", scope.User)
	}

	where.addRange("started_at", scope)

	for _, term := range scope.Query {
		if where.addRequest(term) {
			continue
		}

		switch term.Field {
		case query.FieldText:
			where.addAny(requestContains+" OR "+sessionContains, term.Any)
		case query.FieldSession:
			where.addAny(sessionContains, term.Any)
		case query.FieldUser:
			where.addAny(userContains, term.Any)
		case query.FieldCost:
			where.add(compare("cost_micros", term.Operator), term.Number)
		case query.FieldDuration:
			where.add(compare("duration_ms", term.Operator), term.Number)
		case query.FieldAfter:
			where.add("started_at >= %s", term.Time)
		case query.FieldBefore:
			where.add("started_at < %s", term.Time)
		}
	}

	return where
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
