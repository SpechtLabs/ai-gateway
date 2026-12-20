package schema_test

import (
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/config/file"
	"github.com/spechtlabs/ai-gateway/pkg/config/schema"
)

// An editor shows the description of a key next to it. A key without one
// means a field in pkg/config has no doc comment.
func TestEveryKeyIsDescribed(t *testing.T) {
	t.Parallel()

	keys := 0

	walk("", schema.New(), func(place string, described schema.Object) {
		keys++

		text, _ := described["description"].(string)

		switch {
		case text == "":
			t.Errorf("%s has no description: give its field in pkg/config/types.go a doc comment", place)
		case !strings.HasSuffix(text, "."):
			t.Errorf("%s: the description %q is no full sentence", place, text)
		case strings.Contains(text, "\n") && !strings.Contains(text, "\n\n"):
			t.Errorf("%s: the description keeps the line breaks of the source", place)
		}
	})

	if keys < 100 {
		t.Errorf("the schema has %d keys, which is too few to be the configuration", keys)
	}
}

// Every default the loader applies shows in the schema, with the same
// value, written as the file takes it.
func TestDefaults(t *testing.T) {
	t.Parallel()

	shown := map[string]any{}

	walk("", schema.New(), func(place string, described schema.Object) {
		if value, hasDefault := described["default"]; hasDefault {
			shown[place] = value
		}
	})

	for key, value := range file.Defaults() {
		if text := reflect.ValueOf(value); text.Kind() == reflect.String && text.Len() == 0 {
			if _, isShown := shown[key]; isShown {
				t.Errorf("%s shows an empty default", key)
			}

			continue
		}

		if _, isShown := shown[key]; !isShown {
			t.Errorf("%s has a default in pkg/config/file and none in the schema: is the key spelled as in pkg/config/types.go?", key)
		}
	}

	cases := map[string]any{
		"server.listen":              ":8080",
		"server.drainTimeout":        "10m",
		"server.drainDelay":          "5s",
		"store.keepEvents":           "9600h",
		"failover.openFor":           "2m",
		"development":                false,
		"secrets.mode":               "flag",
		"webSearch.pricePerThousand": 7.0,
		"server.maxBodyMiB":          64,
	}
	for key, want := range cases {
		if shown[key] != want {
			t.Errorf("default of %s = %#v, want %#v", key, shown[key], want)
		}
	}
}

// The values of a named type come from its constants.
func TestAllowedValues(t *testing.T) {
	t.Parallel()

	allowed := map[string][]string{}

	walk("", schema.New(), func(place string, described schema.Object) {
		// The values are the first choice; the second is a variable.
		choices, _ := described["oneOf"].([]schema.Object)
		if len(choices) == 0 {
			return
		}

		if values, isEnum := choices[0]["enum"].([]string); isEnum {
			allowed[place] = values
		}
	})

	cases := map[string][]string{
		"upstreams.*.type":       {"anthropic", "vercel", "bedrock", "foundry", "oracle", "mock"},
		"store.postgres.migrate": {"job", "auto"},
		"budgets[].window.type":  {"fixed", "session"},
	}
	for key, want := range cases {
		if !slices.Equal(allowed[key], want) {
			t.Errorf("values of %s = %v, want %v", key, allowed[key], want)
		}
	}
}

// walk visits every key of the schema with its place in the file.
func walk(place string, described schema.Object, visit func(place string, described schema.Object)) {
	if choices, hasChoices := described["oneOf"].([]schema.Object); hasChoices {
		described = choices[0]
	}

	properties, _ := described["properties"].(schema.Object)
	for _, name := range slices.Sorted(maps.Keys(properties)) {
		inner, _ := properties[name].(schema.Object)
		below := strings.TrimPrefix(place+"."+name, ".")

		visit(below, inner)
		walk(below, inner, visit)
	}

	if items, isList := described["items"].(schema.Object); isList {
		walk(place+"[]", items, visit)
	}

	if others, isMap := described["additionalProperties"].(schema.Object); isMap {
		walk(place+".*", others, visit)
	}
}
