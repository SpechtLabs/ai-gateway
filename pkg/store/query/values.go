package query

import (
	"math"
	"strconv"
	"strings"
	"time"
)

const digits = "0123456789"

// valueTerm reads the filters that take one value.
func valueTerm(field Field, value string) (Term, string) {
	term := Term{Field: field}
	valid := false

	switch field {
	case FieldCost:
		term.Operator, value = cutOperator(value)
		term.Number, valid = micros(value)

		if !valid || term.Operator == "" {
			return Term{}, "cost: takes a comparison in dollars, such as >1 or <=0.25."
		}
	case FieldDuration:
		term.Operator, value = cutOperator(value)
		term.Number, valid = milliseconds(value)

		if !valid || term.Operator == "" {
			return Term{}, "duration: takes a comparison with a unit, such as >30s, <500ms or >=1h30m."
		}
	default:
		term.Time, valid = moment(value)

		if !valid {
			return Term{}, string(field) + ": takes a date such as 2026-12-01, or a time such as 2026-12-01T09:30:00Z."
		}
	}

	return term, ""
}

func cutOperator(value string) (Operator, string) {
	for _, operator := range []Operator{OperatorAtLeast, OperatorAtMost, OperatorMore, OperatorLess} {
		if rest, found := strings.CutPrefix(value, string(operator)); found {
			return operator, rest
		}
	}

	return "", value
}

// micros reads dollars with up to six decimals, without rounding.
func micros(text string) (int64, bool) {
	whole, fraction, hasFraction := strings.Cut(strings.TrimPrefix(strings.TrimSpace(text), "$"), ".")
	if !isNumber(whole, 9) || (hasFraction && !isNumber(fraction, 6)) {
		return 0, false
	}

	amount, parseErr := strconv.ParseInt(whole+fraction+strings.Repeat("0", 6-len(fraction)), 10, 64)

	return amount, parseErr == nil
}

func isNumber(text string, most int) bool {
	return text != "" && len(text) <= most && strings.Trim(text, digits) == ""
}

// milliseconds reads numbers with units, such as 1h30m.
func milliseconds(text string) (int64, bool) {
	total := int64(0)

	for rest := text; rest != ""; {
		number := rest[:len(rest)-len(strings.TrimLeft(rest, digits+"."))]
		rest = rest[len(number):]

		unit, after := cutUnit(rest)
		whole, fraction, hasFraction := strings.Cut(number, ".")

		if unit == 0 || !isNumber(whole, 9) || (hasFraction && (unit == 1 || !isNumber(fraction, 3))) {
			return 0, false
		}

		amount, parseErr := strconv.ParseFloat(number, 64)
		if parseErr != nil {
			return 0, false
		}

		total += int64(math.Round(amount * unit))
		rest = after
	}

	return total, text != ""
}

// cutUnit returns the milliseconds of the unit the text starts with.
func cutUnit(text string) (float64, string) {
	units := []struct {
		name  string
		value float64
	}{{"ms", 1}, {"s", 1000}, {"m", 60_000}, {"h", 3_600_000}}

	for _, unit := range units {
		if rest, found := strings.CutPrefix(text, unit.name); found {
			return unit.value, rest
		}
	}

	return 0, text
}

func moment(text string) (time.Time, bool) {
	if day, parseErr := time.Parse(time.DateOnly, text); parseErr == nil {
		return day, true
	}

	at, parseErr := time.Parse(time.RFC3339, strings.ToUpper(text))

	return at.UTC(), parseErr == nil
}
