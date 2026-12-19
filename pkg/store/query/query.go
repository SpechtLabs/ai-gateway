// Package query reads the filter language of the search, such as
// `model:opus cost:>1 client:codex status:error`. The result is data. Only
// pkg/store/postgres turns it into conditions, with every value as a
// parameter.
//
// web/src/lib/query/grammar.ts is the same parser for the web UI.
// web/testdata/query-cases.json pins both.
//
//	query.go     the types, and Parse
//	tokenize.go  splits a query into its parts
//	values.go    reads amounts, durations and times
package query

import (
	"fmt"
	"slices"
	"strings"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
)

// Field is what a filter looks at.
type Field string

// The fields.
const (
	// FieldText is a word without a name. It is part of a request ID or a
	// session ID.
	FieldText Field = "text"

	// FieldModel is part of the model's name.
	FieldModel Field = "model"

	// FieldUpstream is part of the upstream's name.
	FieldUpstream Field = "upstream"

	// FieldClient is part of the program's name.
	FieldClient Field = "client"

	// FieldUser is part of the user's name or ID.
	FieldUser Field = "user"

	// FieldGroup is the whole name of a group.
	FieldGroup Field = "group"

	// FieldSession is part of the session's ID.
	FieldSession Field = "session"

	// FieldStatus is `error`, `ok` or an HTTP status.
	FieldStatus Field = "status"

	// FieldCost compares the cost.
	FieldCost Field = "cost"

	// FieldDuration compares the duration.
	FieldDuration Field = "duration"

	// FieldAfter is the first moment.
	FieldAfter Field = "after"

	// FieldBefore is the end, which is not included.
	FieldBefore Field = "before"
)

// Operator compares numbers.
type Operator string

// The operators.
const (
	// OperatorMore is >.
	OperatorMore Operator = ">"

	// OperatorLess is <.
	OperatorLess Operator = "<"

	// OperatorAtLeast is >=.
	OperatorAtLeast Operator = ">="

	// OperatorAtMost is <=.
	OperatorAtMost Operator = "<="
)

// The words `status:` takes besides numbers.
const (
	// StatusError is every status from 400.
	StatusError = "error"

	// StatusOK is every status below 400.
	StatusOK = "ok"
)

// maxLength bounds a query. Nobody types more.
const maxLength = 2000

// Term is one filter.
type Term struct {
	// Field is what it looks at.
	Field Field

	// Any are the values of text and status filters. One has to match.
	Any []string

	// Operator is set for cost and duration.
	Operator Operator

	// Number is in millionths of a dollar for cost, and in milliseconds for
	// duration.
	Number int64

	// Time is set for after and before.
	Time time.Time
}

// Query is a list of filters that all have to match.
type Query []Term

// Parse reads a query. The error is for the person who typed it.
func Parse(text string) (Query, humane.Error) {
	if len(text) > maxLength {
		return nil, humane.New("The filter is too long.", fmt.Sprintf("Use at most %d characters.", maxLength))
	}

	var parsed Query

	for _, part := range tokenize(text) {
		term, problem := part.term()
		if problem != "" {
			return nil, humane.New(problem, "Correct the filter, such as `model:opus cost:>1 status:error`.")
		}

		parsed = append(parsed, term)
	}

	return parsed, nil
}

// term returns the filter, or what is wrong with it.
func (part token) term() (Term, string) {
	if part.unterminated {
		return Term{}, `The closing " is missing.`
	}

	if !part.named {
		if part.values[0] == "" {
			return Term{}, "The quotes are empty."
		}

		return Term{Field: FieldText, Any: part.values}, ""
	}

	field := Field(part.name)

	if !known(field) {
		return Term{}, fmt.Sprintf("There is no filter %q. Put the text in quotes to search for it as it is.", part.name)
	}

	if slices.Contains(part.values, "") {
		return Term{}, part.name + ": needs a value."
	}

	switch field {
	case FieldStatus:
		return statusTerm(part.values)
	case FieldCost, FieldDuration, FieldAfter, FieldBefore:
		if len(part.values) > 1 {
			return Term{}, part.name + ": takes one value."
		}

		return valueTerm(field, part.values[0])
	default:
		return Term{Field: field, Any: part.values}, ""
	}
}

func known(field Field) bool {
	return slices.Contains([]Field{
		FieldModel, FieldUpstream, FieldClient, FieldUser, FieldGroup, FieldSession,
		FieldStatus, FieldCost, FieldDuration, FieldAfter, FieldBefore,
	}, field)
}

func statusTerm(values []string) (Term, string) {
	term := Term{Field: FieldStatus}

	for _, value := range values {
		value = strings.ToLower(value)
		if value != StatusError && value != StatusOK && !isStatus(value) {
			return Term{}, "status: takes error, ok or a number such as 429."
		}

		term.Any = append(term.Any, value)
	}

	return term, ""
}

func isStatus(value string) bool {
	return len(value) == 3 && value >= "100" && value <= "599" && strings.Trim(value, "0123456789") == ""
}
