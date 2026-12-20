package config

import (
	"fmt"
	"reflect"
	"strconv"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"
)

const (
	wordFree      = "free"
	wordUnlimited = "unlimited"
)

// DecodeValue converts the values that are easier to read in the file than
// in a program: `80%`, `unlimited` and `price: free`. It has the signature
// of a mapstructure hook.
func DecodeValue(_, target reflect.Type, value any) (any, error) {
	switch target {
	case reflect.TypeFor[Percent]():
		return decodePercent(value)
	case reflect.TypeFor[Limit]():
		return decodeLimit(value)
	case reflect.TypeFor[Alias]():
		if model, isName := value.(string); isName {
			return Alias{Model: model}, nil
		}
	case reflect.TypeFor[Price]():
		if value == wordFree {
			return Price{Free: true}, nil
		}
	}

	return value, nil
}

func decodePercent(value any) (any, error) {
	text, isText := value.(string)
	if !isText {
		return nil, humane.New(fmt.Sprintf("%v is not a percentage.", value), "Write it as `80%`.")
	}

	number, parseErr := strconv.ParseFloat(strings.TrimSuffix(text, "%"), 64)
	if parseErr != nil || !strings.HasSuffix(text, "%") || number < 0 || number > 100 {
		return nil, humane.New(fmt.Sprintf("%q is not a percentage.", text), "Write it as `80%`, between 0% and 100%.")
	}

	return Percent(number), nil
}

func decodeLimit(value any) (any, error) {
	switch number := value.(type) {
	case Limit:
		return number, nil
	case int:
		value = float64(number)
	case string:
		if number == wordUnlimited {
			return Limit{Unlimited: true}, nil
		}

		parsed, parseErr := strconv.ParseFloat(number, 64)
		if parseErr != nil {
			return nil, humane.New(fmt.Sprintf("%q is not a limit.", number), "Write an amount of US dollars or `unlimited`.")
		}

		value = parsed
	}

	dollars, isNumber := value.(float64)
	if !isNumber || dollars < 0 {
		return nil, humane.New(fmt.Sprintf("%v is not a limit.", value), "Write an amount of US dollars or `unlimited`.")
	}

	return Limit{Dollars: dollars}, nil
}

// ParseLimit reads a limit from text, as in the limits file.
func ParseLimit(text string) (Limit, humane.Error) {
	decoded, decodeErr := decodeLimit(text)
	if decodeErr != nil {
		return Limit{}, humane.Wrap(decodeErr, fmt.Sprintf("%q is not a limit.", text), "Write an amount of US dollars or `unlimited`.")
	}

	limit, _ := decoded.(Limit)

	return limit, nil
}
