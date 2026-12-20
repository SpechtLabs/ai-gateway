// Package schema describes the configuration file as JSON Schema, so that
// editors complete keys, show what a key does and mark mistakes.
//
//	schema.go  the structure, from the types the file is decoded into
//	docs.go    the descriptions and the allowed values, from the doc
//	           comments and constants of those types
//
// Nothing here is written by hand: the structure follows the struct tags,
// a description is the doc comment of its field, and a default is the one
// the loader applies. A field without a doc comment fails the tests.
package schema

import (
	"maps"
	"reflect"
	"strings"
	"time"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/config/file"
)

// Object is a JSON object.
type Object = map[string]any

const (
	keyType        = "type"
	keyDescription = "description"
	keyDefault     = "default"
	keyPattern     = "pattern"
	keyChoices     = "oneOf"
	typeString     = "string"
	typeNumber     = "number"

	// variable is `${NAME}` or `${NAME:-fallback}`, which the loader
	// replaces before it reads the file. It can stand for any value, so
	// every value that isn't text may also be text with a variable in it.
	variable = `\$\{[A-Z][A-Z0-9_]*(:-[^}]*)?\}`

	patternVariable = `^.*` + variable + `.*$`

	// The forms of the values that have a decoder of their own in
	// pkg/config, as the decoder takes them.
	patternDuration = `^(([0-9]+(\.[0-9]+)?(ns|us|µs|ms|s|m|h))+|.*` + variable + `.*)$`
	patternPercent  = `^((100(\.0+)?|[0-9]{1,2}(\.[0-9]+)?)%|.*` + variable + `.*)$`
	patternAmount   = `^([0-9]+(\.[0-9]+)?|.*` + variable + `.*)$`
)

// scalar describes a value that is no text: the kind itself, or text with
// a variable.
func scalar(kind string) Object {
	return Object{keyType: []string{kind, typeString}, keyPattern: patternVariable}
}

// writer carries what the structure alone doesn't say.
type writer struct {
	docs     *docs
	defaults Object
}

// New returns the schema.
func New() Object {
	schema := writer{docs: readDocs(config.TypesSource()), defaults: file.Defaults()}

	described := schema.describe(reflect.TypeFor[config.Config](), "")
	described["$schema"] = "https://json-schema.org/draft/2020-12/schema"
	described["title"] = "AI gateway configuration"
	described[keyDescription] = "The configuration file of the AI gateway. `aigw config validate` checks it."

	return described
}

// describe follows the struct tags the file is decoded with. The path is
// the place of the value in the file, and empty below a list or a map,
// where no default applies.
func (schema writer) describe(kind reflect.Type, path string) Object {
	switch kind {
	case reflect.TypeFor[time.Duration]():
		return Object{keyType: typeString, keyPattern: patternDuration, "examples": []string{"30s", "10m", "2h"}}
	case reflect.TypeFor[config.Percent]():
		return Object{keyType: typeString, keyPattern: patternPercent, "examples": []string{"80%"}}
	case reflect.TypeFor[config.Limit]():
		// The file takes an amount as a number, and as text where a
		// person put it in quotes.
		return Object{keyChoices: []Object{
			{keyType: typeNumber, "minimum": 0, keyDescription: "An amount of US dollars."},
			{keyType: typeString, keyPattern: patternAmount, keyDescription: "An amount of US dollars, in quotes or from a variable."},
			{"const": "unlimited", keyDescription: "No limit."},
		}, "examples": []any{25, "unlimited"}}
	}

	switch kind.Kind() { //nolint:exhaustive // The configuration has no other kinds.
	case reflect.Pointer:
		return schema.describe(kind.Elem(), path)
	case reflect.Slice:
		return Object{keyType: "array", "items": schema.describe(kind.Elem(), "")}
	case reflect.Map:
		return Object{keyType: "object", "additionalProperties": schema.describe(kind.Elem(), "")}
	case reflect.Struct:
		described := Object{keyType: "object", "additionalProperties": false, "properties": schema.properties(kind, path)}
		// These two have a short form next to the block. The block comes
		// first: it is what has keys of its own.
		switch kind {
		case reflect.TypeFor[config.Price]():
			return Object{keyChoices: []Object{described, {"const": "free", keyDescription: schema.docs.field(kind.Name(), "Free", "`free`")}}}
		case reflect.TypeFor[config.Alias]():
			return Object{keyChoices: []Object{described, {keyType: typeString, keyDescription: schema.docs.field(kind.Name(), "Model", "A name alone")}}}
		}

		return described
	case reflect.Bool:
		return scalar("boolean")
	case reflect.String:
		return schema.text(kind)
	case reflect.Int, reflect.Int64:
		return scalar("integer")
	case reflect.Float64:
		return scalar(typeNumber)
	default:
		return Object{}
	}
}

// text describes a string, with its values if the type lists them. A
// variable can stand for one of the values.
func (schema writer) text(kind reflect.Type) Object {
	values := schema.docs.values[kind.Name()]
	if len(values) == 0 {
		return Object{keyType: typeString}
	}

	return Object{keyChoices: []Object{{keyType: typeString, "enum": values}, {keyType: typeString, keyPattern: patternVariable}}}
}

func (schema writer) properties(kind reflect.Type, path string) Object {
	found := Object{}

	for field := range kind.Fields() {
		name, options, _ := strings.Cut(field.Tag.Get("mapstructure"), ",")
		if options == "squash" {
			maps.Copy(found, schema.properties(field.Type, path))

			continue
		}

		if name == "" || name == "-" {
			continue
		}

		place := name
		if path != "" {
			place = path + "." + name
		}

		described := schema.describe(field.Type, place)
		if text := schema.docs.field(kind.Name(), field.Name, name); text != "" {
			described[keyDescription] = text
		}

		if value, hasDefault := schema.fallback(place); hasDefault {
			described[keyDefault] = value
		}

		found[name] = described
	}

	return found
}

// fallback returns the default of a key in the form the file takes. An
// empty text is no default worth showing.
func (schema writer) fallback(place string) (any, bool) { //nolint:golint-sl,nolintlint // A default has the type of its key.
	value, hasDefault := schema.defaults[place]
	if !hasDefault {
		return nil, false
	}

	switch value := value.(type) {
	case time.Duration:
		return span(value), true
	case string:
		return value, value != ""
	default:
		if text := reflect.ValueOf(value); text.Kind() == reflect.String {
			return text.String(), text.Len() > 0
		}

		return value, true
	}
}

// span writes a duration as a person would in the file: `10m` and not
// `10m0s`.
func span(value time.Duration) string {
	text := value.String()
	if minutes, whole := strings.CutSuffix(text, "m0s"); whole {
		text = minutes + "m"
	}

	if hours, whole := strings.CutSuffix(text, "h0m"); whole {
		text = hours + "h"
	}

	return text
}
