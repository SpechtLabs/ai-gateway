package filter

import (
	"fmt"
	"strconv"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"
	filtrs "github.com/spechtlabs/filtrs-go"
)

// maxDepth bounds how deep a filter nests. Postgres would give up later, with
// a message nobody understands.
const maxDepth = 40

// value is a piece of SQL with its type.
type value struct {
	sql  string
	kind Kind

	// column is set for a property.
	column *Column

	// items are the parts of a list written in the filter.
	items []value

	// text is set for a string written in the filter.
	text *string
}

// compiler walks a filter. The SQL it writes consists of constants of this
// package and of the columns. What people typed only ever becomes a
// parameter.
type compiler struct {
	columns   Columns
	arguments []any //nolint:golint-sl,nolintlint // pgx takes parameters of any type.
}

// SQL returns the filter as a condition for a WHERE clause, and the
// parameters with the new ones added. The zero filter gives an empty
// condition.
func (filter Filter) SQL(columns Columns, arguments []any) (string, []any, humane.Error) { //nolint:golint-sl,nolintlint // pgx takes parameters of any type.
	if filter.Empty() {
		return "", arguments, nil
	}

	compiling := &compiler{columns: columns, arguments: arguments}

	root, compileErr := compiling.node(filter.root, 0)
	if compileErr != nil {
		return "", arguments, compileErr
	}

	condition, conditionErr := compiling.truthy(root)
	if conditionErr != nil {
		return "", arguments, conditionErr
	}

	return condition, compiling.arguments, nil
}

// bind adds a parameter and returns its placeholder.
func (compiling *compiler) bind(argument any) string { //nolint:golint-sl,nolintlint // pgx takes parameters of any type.
	compiling.arguments = append(compiling.arguments, argument)

	return "$" + strconv.Itoa(len(compiling.arguments))
}

func (compiling *compiler) node(node filtrs.Node, depth int) (value, humane.Error) {
	if depth > maxDepth {
		return value{}, problem("The filter is nested too deeply.", "Use fewer parentheses.")
	}

	switch typed := node.(type) {
	case *filtrs.Literal:
		return compiling.literal(typed.Value)
	case *filtrs.Property:
		return compiling.property(typed.Name)
	case *filtrs.Call:
		return compiling.call(typed, depth)
	case *filtrs.Logical:
		return compiling.logical(typed, depth)
	case *filtrs.Unary:
		return compiling.not(typed, depth)
	case *filtrs.Binary:
		return compiling.binary(typed, depth)
	case *filtrs.Like:
		return compiling.like(typed, depth)
	case *filtrs.Regex:
		return value{}, problem("`matches` isn't available here.", "Use `like` with `*` for any text, such as `model like \"claude-*\"`.")
	default:
		return value{}, problem("The filter has a part this search doesn't know.", "Write a filter such as `"+example+"`.")
	}
}

func (compiling *compiler) property(name string) (value, humane.Error) {
	column, known := compiling.columns[name]
	if known {
		return value{sql: column.SQL, kind: column.Kind, column: &column}, nil
	}

	if _, exists := allColumns()[name]; exists {
		if strings.HasPrefix(name, sessionPrefix) {
			return value{}, problem(fmt.Sprintf("`%s` only works in the list of sessions.", name), "Here, filter single requests, such as with `cost > 1`.")
		}

		return value{}, problem(fmt.Sprintf("`%s` can't be used in this view.", name), "Open the search to filter by it.")
	}

	return value{}, problem(fmt.Sprintf("There is no property `%s`.", name), "Did you mean `"+closest(name)+"`? Text needs quotes, such as `model == \"opus\"`.")
}

// closest returns the property that is most like the name.
func closest(name string) string {
	best, bestDistance := "", -1

	for _, property := range Properties() {
		if distance := distance(strings.ToLower(name), property.Name); bestDistance < 0 || distance < bestDistance {
			best, bestDistance = property.Name, distance
		}
	}

	return best
}

// distance counts the edits that turn one word into the other.
func distance(from, target string) int {
	row := make([]int, len(target)+1)
	for index := range row {
		row[index] = index
	}

	for i := 1; i <= len(from); i++ {
		previous := row[0]
		row[0] = i

		for j := 1; j <= len(target); j++ {
			replaced := previous
			if from[i-1] != target[j-1] {
				replaced++
			}

			previous = row[j]
			row[j] = min(replaced, row[j]+1, row[j-1]+1)
		}
	}

	return row[len(target)]
}

func (compiling *compiler) logical(node *filtrs.Logical, depth int) (value, humane.Error) {
	sides := make([]string, 0, 2)

	for _, side := range []filtrs.Node{node.Left, node.Right} {
		compiled, compileErr := compiling.node(side, depth+1)
		if compileErr != nil {
			return value{}, compileErr
		}

		condition, conditionErr := compiling.truthy(compiled)
		if conditionErr != nil {
			return value{}, conditionErr
		}

		sides = append(sides, condition)
	}

	joiner := " AND "
	if node.Operator == filtrs.OpOr {
		joiner = " OR "
	} else if node.Operator != filtrs.OpAnd {
		return value{}, unknownOperator(node.Operator)
	}

	return value{sql: "(" + strings.Join(sides, joiner) + ")", kind: KindBool}, nil
}

func (compiling *compiler) not(node *filtrs.Unary, depth int) (value, humane.Error) {
	if node.Operator != filtrs.OpNot {
		return value{}, unknownOperator(node.Operator)
	}

	operand, compileErr := compiling.node(node.Operand, depth+1)
	if compileErr != nil {
		return value{}, compileErr
	}

	condition, conditionErr := compiling.truthy(operand)
	if conditionErr != nil {
		return value{}, conditionErr
	}

	return value{sql: "(NOT " + condition + ")", kind: KindBool}, nil
}

// truthy turns a value into a condition the way filt-rs does: empty text, 0
// and an empty list count as false.
func (compiling *compiler) truthy(operand value) (string, humane.Error) {
	switch operand.kind {
	case KindBool:
		return operand.sql, nil
	case KindText:
		return "(" + operand.sql + " <> '')", nil
	case KindNumber, KindDuration:
		return "(" + operand.sql + " <> 0)", nil
	case KindList:
		return "(cardinality(" + operand.sql + ") > 0)", nil
	case kindNull:
		return "FALSE", nil
	default:
		return "", problem("A part of the filter is a value, not a condition.", "Compare it with something, such as `started > ago(1h)`.")
	}
}

func unknownOperator(operator string) humane.Error {
	return problem(fmt.Sprintf("The operator `%s` isn't available here.", operator), "Use one of `==`, `!=`, `<`, `>`, `contains`, `in`, `startswith`, `endswith` and `like`.")
}

// problem is a mistake of the person who typed the filter.
func problem(message string, advice ...string) humane.Error {
	return humane.New(message, advice...)
}

func article(kind Kind) string {
	switch kind {
	case KindBool:
		return "true or false"
	case KindNumber:
		return "a number"
	case KindText:
		return "text"
	case KindTime:
		return "a time"
	case KindDuration:
		return "a duration such as 90s"
	case KindList, kindTuple:
		return "a list"
	default:
		return "null"
	}
}
