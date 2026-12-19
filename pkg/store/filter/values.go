package filter

import (
	"fmt"
	"math"
	"strconv"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
	filtrs "github.com/spechtlabs/filtrs-go"
)

// literal turns something written in the filter into a parameter. A list
// stays as it is until an operator uses it.
func (compiling *compiler) literal(written any) (value, humane.Error) { //nolint:golint-sl,nolintlint // A literal has one of several types.
	switch typed := written.(type) {
	case nil:
		return value{sql: "NULL", kind: kindNull}, nil
	case bool:
		if typed {
			return value{sql: "TRUE", kind: KindBool}, nil
		}

		return value{sql: "FALSE", kind: KindBool}, nil
	case float64:
		return value{sql: compiling.bind(typed) + "::double precision", kind: KindNumber}, nil
	case string:
		return value{sql: compiling.bind(typed) + "::text", kind: KindText, text: &typed}, nil
	case time.Duration:
		return value{sql: compiling.bind(typed.Milliseconds()) + "::bigint", kind: KindDuration}, nil
	case time.Time:
		return value{sql: compiling.bind(typed) + "::timestamptz", kind: KindTime}, nil
	case []any:
		return tuple(typed)
	default:
		return value{}, problem("The filter has a value this search doesn't know.", "Use text in quotes, numbers, durations such as `90s`, `true`, `false` and `null`.")
	}
}

// tuple checks a list written in the filter. Its items are all text or all
// numbers.
func tuple(written []any) (value, humane.Error) { //nolint:golint-sl,nolintlint // A literal has one of several types.
	list := value{kind: kindTuple}

	for _, item := range written {
		switch typed := item.(type) {
		case string:
			list.items = append(list.items, value{kind: KindText, text: &typed})
		case float64:
			if math.IsInf(typed, 0) || math.IsNaN(typed) {
				return value{}, problem("A number in the filter is too large.", "Use a smaller one.")
			}

			list.items = append(list.items, value{kind: KindNumber, sql: strconv.FormatFloat(typed, 'f', -1, 64)})
		default:
			return value{}, problem("A list in the filter has something that is neither text nor a number.", "Write lists such as `[\"codex\", \"claude-code\"]` or `[429, 529]`.")
		}

		if list.items[0].kind != list.items[len(list.items)-1].kind {
			return value{}, problem("A list in the filter mixes text and numbers.", "Use one kind per list.")
		}
	}

	if len(list.items) == 0 {
		return value{}, problem("A list in the filter is empty.", "Put at least one value into it, such as `[\"codex\"]`.")
	}

	return list, nil
}

// call translates the functions of filt-rs that Postgres has a counterpart
// for.
func (compiling *compiler) call(node *filtrs.Call, depth int) (value, humane.Error) {
	arguments := make([]value, 0, len(node.Args))

	for _, argument := range node.Args {
		compiled, compileErr := compiling.node(argument, depth+1)
		if compileErr != nil {
			return value{}, compileErr
		}

		arguments = append(arguments, compiled)
	}

	switch {
	case node.Function == "now" && len(arguments) == 0:
		return value{sql: "now()", kind: KindTime}, nil
	case node.Function == "ago" && len(arguments) == 1 && arguments[0].kind == KindDuration:
		return value{sql: "(now() - " + interval(arguments[0]) + ")", kind: KindTime}, nil
	case node.Function == "datetime" && len(arguments) == 1 && arguments[0].text != nil:
		return compiling.moment(*arguments[0].text)
	case node.Function == "trim" && len(arguments) == 1 && arguments[0].kind == KindText:
		return value{sql: "btrim(" + arguments[0].sql + ")", kind: KindText}, nil
	}

	return value{}, problem(fmt.Sprintf("`%s(...)` can't be used like this here.", node.Function),
		"Use `now()`, `ago(1h)`, `datetime(\"2026-12-01\")` or `trim(text)`.")
}

// moment reads the text of `datetime("...")`. The parameter of the text
// stays bound, so it is replaced by the time.
func (compiling *compiler) moment(text string) (value, humane.Error) {
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05", "2006-01-02 15:04:05", "2006-01-02"} {
		at, parseErr := time.Parse(layout, text)
		if parseErr != nil {
			continue
		}

		compiling.arguments[len(compiling.arguments)-1] = at.UTC()

		return value{sql: fmt.Sprintf("$%d::timestamptz", len(compiling.arguments)), kind: KindTime}, nil
	}

	return value{}, problem(fmt.Sprintf("%q is not a time.", text), "Write it such as `datetime(\"2026-12-01\")` or `datetime(\"2026-12-01T09:00:00Z\")`.")
}

// interval turns milliseconds into an interval.
func interval(duration value) string {
	return "make_interval(secs => " + duration.sql + " / 1000.0)"
}

// arithmetic adds or subtracts.
func arithmetic(left value, operator string, right value) (value, humane.Error) {
	switch {
	case left.kind == KindNumber && right.kind == KindNumber:
		return value{sql: "(" + left.sql + " " + operator + " " + right.sql + ")", kind: KindNumber}, nil
	case left.kind == KindDuration && right.kind == KindDuration:
		return value{sql: "(" + left.sql + " " + operator + " " + right.sql + ")", kind: KindDuration}, nil
	case left.kind == KindTime && right.kind == KindDuration:
		return value{sql: "(" + left.sql + " " + operator + " " + interval(right) + ")", kind: KindTime}, nil
	}

	return value{}, problem(fmt.Sprintf("`%s` can't combine %s with %s.", operator, article(left.kind), article(right.kind)),
		"Add or subtract two numbers, two durations, or a duration from a time such as `now() - 2h`.")
}
