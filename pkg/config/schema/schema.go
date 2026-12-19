// Package schema describes the configuration file as JSON Schema, so that
// editors complete keys and mark mistakes.
package schema

import (
	"maps"
	"reflect"
	"strings"
	"time"

	"github.com/spechtlabs/ai-gateway/pkg/config"
)

// Object is a JSON object.
type Object = map[string]any

const (
	keyType    = "type"
	typeString = "string"
)

// New returns the schema.
func New() Object {
	described := describe(reflect.TypeFor[config.Config]())
	described["$schema"] = "https://json-schema.org/draft/2020-12/schema"
	described["title"] = "AI gateway configuration"

	return described
}

// describe follows the struct tags the file is decoded with.
func describe(kind reflect.Type) Object {
	switch kind {
	case reflect.TypeFor[time.Duration]():
		return Object{keyType: typeString, "examples": []string{"30s", "10m", "2h"}}
	case reflect.TypeFor[config.Percent]():
		return Object{keyType: []string{typeString, "number"}, "examples": []string{"80%"}}
	case reflect.TypeFor[config.Limit]():
		return Object{keyType: []string{"number", typeString}, "description": "US dollars, or `unlimited`"}
	}

	switch kind.Kind() { //nolint:exhaustive // The configuration has no other kinds.
	case reflect.Pointer:
		return describe(kind.Elem())
	case reflect.Slice:
		return Object{keyType: "array", "items": describe(kind.Elem())}
	case reflect.Map:
		return Object{keyType: "object", "additionalProperties": describe(kind.Elem())}
	case reflect.Struct:
		described := Object{keyType: "object", "additionalProperties": false, "properties": properties(kind)}
		if kind == reflect.TypeFor[config.Price]() {
			return Object{"anyOf": []Object{described, {"const": "free"}}}
		}

		return described
	case reflect.Bool:
		return Object{keyType: "boolean"}
	case reflect.String:
		return Object{keyType: typeString}
	case reflect.Int, reflect.Int64:
		return Object{keyType: "integer"}
	case reflect.Float64:
		return Object{keyType: "number"}
	default:
		return Object{}
	}
}

func properties(kind reflect.Type) Object {
	found := Object{}

	for field := range kind.Fields() {
		name, options, _ := strings.Cut(field.Tag.Get("mapstructure"), ",")
		if options == "squash" {
			maps.Copy(found, properties(field.Type))

			continue
		}

		if name != "" && name != "-" {
			found[name] = describe(field.Type)
		}
	}

	return found
}
