package filter

import (
	"fmt"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"
	filtrs "github.com/spechtlabs/filtrs-go"
)

// The comparisons with their SQL.
var ordered = map[string]string{
	filtrs.OpGreater: ">", filtrs.OpLess: "<", filtrs.OpGreaterEqual: ">=", filtrs.OpLessEqual: "<=",
}

func (compiling *compiler) binary(node *filtrs.Binary, depth int) (value, humane.Error) {
	left, leftErr := compiling.node(node.Left, depth+1)
	if leftErr != nil {
		return value{}, leftErr
	}

	right, rightErr := compiling.node(node.Right, depth+1)
	if rightErr != nil {
		return value{}, rightErr
	}

	exact := strings.HasSuffix(node.Operator, "_cs")

	switch strings.TrimSuffix(node.Operator, "_cs") {
	case filtrs.OpPlus, filtrs.OpMinus:
		return arithmetic(left, node.Operator, right)
	case filtrs.OpEquals:
		return equal(left, right, "")
	case filtrs.OpNotEquals:
		return equal(left, right, "NOT ")
	case filtrs.OpGreater, filtrs.OpLess, filtrs.OpGreaterEqual, filtrs.OpLessEqual:
		return order(left, node.Operator, right)
	case filtrs.OpContains:
		return compiling.contains(left, right, exact)
	case filtrs.OpIn:
		return compiling.contains(right, left, exact)
	case filtrs.OpStartsWith:
		return affix(left, right, exact, "starts_with(%s, %s)")
	case filtrs.OpEndsWith:
		return affix(left, right, exact, "(right(%[1]s, length(%[2]s)) = %[2]s)")
	}

	return value{}, unknownOperator(node.Operator)
}

// equal compares two values of the same kind. `null` stands for empty text
// and for an empty list, because no column here can be missing.
func equal(left, right value, negation string) (value, humane.Error) {
	if left.kind == kindNull {
		left, right = right, left
	}

	condition := ""

	switch {
	case right.kind == kindNull && left.kind == KindText:
		condition = left.sql + " = ''"
	case right.kind == kindNull && left.kind == KindList:
		condition = "cardinality(" + left.sql + ") = 0"
	case right.kind == kindNull && left.kind == kindNull:
		condition = "TRUE"
	case right.kind == kindNull:
		return value{}, problem("Only text and lists can be compared with `null` here.", "Compare a number with a number, such as `status == 200`.")
	case left.kind != right.kind || left.kind == KindList || left.kind == kindTuple:
		return value{}, mismatch("==", left, right)
	case left.kind == KindText:
		condition = fold(left, false) + " = " + fold(right, false)
	default:
		condition = left.sql + " = " + right.sql
	}

	return value{sql: "(" + negation + "(" + condition + "))", kind: KindBool}, nil
}

func order(left value, operator string, right value) (value, humane.Error) {
	comparable := left.kind == KindNumber || left.kind == KindTime || left.kind == KindDuration
	if left.kind != right.kind || !comparable {
		return value{}, mismatch(operator, left, right)
	}

	return value{sql: "(" + left.sql + " " + ordered[operator] + " " + right.sql + ")", kind: KindBool}, nil
}

// contains looks for a needle: text in text, or a value in a list.
func (compiling *compiler) contains(haystack, needle value, exact bool) (value, humane.Error) {
	switch {
	case haystack.kind == KindText && needle.kind == KindText:
		return value{sql: "(strpos(" + fold(haystack, exact) + ", " + fold(needle, exact) + ") > 0)", kind: KindBool}, nil
	case haystack.kind == KindList && needle.kind == KindText:
		return value{
			sql:  "(EXISTS (SELECT 1 FROM unnest(" + haystack.sql + ") AS item WHERE " + fold(value{sql: "item", kind: KindText}, exact) + " = " + fold(needle, exact) + "))",
			kind: KindBool,
		}, nil
	case haystack.kind == kindTuple && needle.kind == haystack.items[0].kind:
		return compiling.oneOf(haystack, needle, exact), nil
	}

	return value{}, problem(fmt.Sprintf("Can't look for %s in %s.", article(needle.kind), article(haystack.kind)),
		"Look for text in text or in a list, such as `model contains \"opus\"`, `client in [\"codex\", \"zed\"]` or `\"engineering\" in groups`.")
}

// oneOf compares with a list written in the filter, which becomes one
// parameter.
func (compiling *compiler) oneOf(list, needle value, exact bool) value {
	if needle.kind == KindNumber {
		numbers := make([]string, 0, len(list.items))
		for _, item := range list.items {
			numbers = append(numbers, item.sql)
		}

		// The numbers were floats a moment ago, so they are safe to print.
		return value{sql: "(" + needle.sql + " IN (" + strings.Join(numbers, ", ") + "))", kind: KindBool}
	}

	texts := make([]string, 0, len(list.items))

	for _, item := range list.items {
		if exact {
			texts = append(texts, *item.text)
		} else {
			texts = append(texts, strings.ToLower(*item.text))
		}
	}

	return value{sql: "(" + fold(needle, exact) + " = ANY(" + compiling.bind(texts) + "::text[]))", kind: KindBool}
}

// affix checks the start or the end of text.
func affix(whole, part value, exact bool, pattern string) (value, humane.Error) {
	if whole.kind != KindText || part.kind != KindText {
		return value{}, problem(fmt.Sprintf("Can't check how %s starts or ends with %s.", article(whole.kind), article(part.kind)),
			"Use text on both sides, such as `model startswith \"claude-\"`.")
	}

	return value{sql: fmt.Sprintf(pattern, fold(whole, exact), fold(part, exact)), kind: KindBool}, nil
}

// like matches a pattern in which `*` is any text and `?` one character.
func (compiling *compiler) like(node *filtrs.Like, depth int) (value, humane.Error) {
	operand, compileErr := compiling.node(node.Operand, depth+1)
	if compileErr != nil {
		return value{}, compileErr
	}

	if operand.kind != KindText {
		return value{}, problem(fmt.Sprintf("`like` needs text on its left, not %s.", article(operand.kind)), "Use it such as `model like \"claude-*\"`.")
	}

	pattern := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`, `*`, `%`, `?`, `_`).Replace(node.Pattern)

	operator := " ILIKE "
	if node.CaseSensitive {
		operator = " LIKE "
	}

	return value{sql: "(" + operand.sql + operator + compiling.bind(pattern) + "::text)", kind: KindBool}, nil
}

// fold makes text comparable without regard to case, as filt-rs compares it
// unless the operator ends in `_cs`.
func fold(text value, exact bool) string {
	if exact {
		return text.sql
	}

	return "lower(" + text.sql + ")"
}

func mismatch(operator string, left, right value) humane.Error {
	return problem(fmt.Sprintf("`%s` can't compare %s with %s.", strings.TrimSpace(operator), article(left.kind), article(right.kind)),
		"Put values of the same kind on both sides. Text needs quotes, and a duration a unit, such as `duration > 90s`.")
}
