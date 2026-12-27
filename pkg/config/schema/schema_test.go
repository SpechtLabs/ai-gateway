package schema_test

import (
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"

	"github.com/spechtlabs/ai-gateway/pkg/config/schema"
)

// root is the repository, seen from this package.
const root = "../../.."

// notConfigs are the YAML files below the checked directories that are no
// configuration of the gateway.
// sketches are pages whose YAML shows parts of a block out of their place.
var sketches = []string{"docs/plan.md"} //nolint:gochecknoglobals // An immutable table.

var notConfigs = map[string]string{ //nolint:gochecknoglobals // An immutable table.
	"docs/config.example.lock.yaml":        "the lock file of the example, written by `aigw config lock`",
	"deploy/local/grafana/dashboards.yaml": "Grafana's list of dashboards",
	"docs/roadmap.yml":                     "the road map the documentation site renders",
}

// Editors must accept every configuration in the repository, or people
// stop trusting the red lines. A new YAML file below these directories is
// checked without being named here; one that is no configuration goes into
// notConfigs.
func TestConfigsFit(t *testing.T) {
	t.Parallel()

	described := schema.New()
	checked := 0

	for _, directory := range []string{"docs", "deploy/local"} {
		walkErr := filepath.WalkDir(filepath.Join(root, directory), func(path string, entry fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}

			// What the documentation site builds and downloads is not ours.
			if entry.IsDir() && (strings.HasPrefix(entry.Name(), ".") || entry.Name() == "node_modules") {
				return filepath.SkipDir
			}

			name, _ := filepath.Rel(root, path)
			if _, other := notConfigs[filepath.ToSlash(name)]; other || entry.IsDir() || !slices.Contains([]string{".yaml", ".yml"}, filepath.Ext(path)) {
				return nil
			}

			content, readErr := os.ReadFile(path)
			if readErr != nil {
				return readErr
			}

			var value any
			if decodeErr := yaml.Unmarshal(content, &value); decodeErr != nil {
				return decodeErr
			}

			checked++

			for _, problem := range problems("", value, described) {
				t.Errorf("%s: %s", name, problem)
			}

			return nil
		})
		if walkErr != nil {
			t.Fatal(walkErr)
		}
	}

	if checked < 2 {
		t.Errorf("only %d configurations were found, so the directories have moved", checked)
	}
}

// fence finds a block of YAML in a page of the documentation.
var fence = regexp.MustCompile("(?ms)^```ya?ml[^\n]*\n(.*?)^```") //nolint:gochecknoglobals // A compiled pattern, never changed.

// The pages show parts of a configuration. A part is checked when all its
// top keys are keys of the configuration; other YAML, such as a manifest
// for Kubernetes, is none of this test's business.
func TestExamplesInPagesFit(t *testing.T) {
	t.Parallel()

	described := schema.New()
	top, _ := described["properties"].(schema.Object)
	checked := 0

	walkErr := filepath.WalkDir(filepath.Join(root, "docs"), func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}

		if entry.IsDir() && (strings.HasPrefix(entry.Name(), ".") || entry.Name() == "node_modules") {
			return filepath.SkipDir
		}

		if entry.IsDir() || filepath.Ext(path) != ".md" {
			return nil
		}

		page, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}

		name, _ := filepath.Rel(root, path)
		if slices.Contains(sketches, filepath.ToSlash(name)) {
			return nil
		}

		for number, block := range fence.FindAllSubmatch(page, -1) {
			var value map[string]any
			if yaml.Unmarshal(block[1], &value) != nil || len(value) == 0 || !within(value, top) {
				continue
			}

			checked++

			for _, problem := range problems("", value, described) {
				t.Errorf("%s, YAML block %d: %s", name, number+1, problem)
			}
		}

		return nil
	})
	if walkErr != nil {
		t.Fatal(walkErr)
	}

	if checked < 10 {
		t.Errorf("only %d examples were found in the pages, so the pattern for a block is wrong", checked)
	}
}

// within reports whether every key of the value is one of the properties.
func within(value map[string]any, properties schema.Object) bool {
	for key := range value {
		if _, known := properties[key]; !known {
			return false
		}
	}

	return true
}

// The values with a decoder of their own, in every form the decoder takes
// and in forms it refuses.
func TestShortForms(t *testing.T) {
	t.Parallel()

	described := schema.New()

	cases := []struct {
		name string
		yaml string
		want string
	}{
		{name: "an alias as a name", yaml: "aliases: {opus: claude-opus-5-5}"},
		{name: "an alias as a block", yaml: "aliases: {opus: {model: claude-opus-5-5, displayName: Opus, metadata: {tier: 1}}}"},
		{name: "an alias with an unknown key", yaml: "aliases: {opus: {model: claude-opus-5-5, name: Opus}}", want: ".aliases.opus"},
		{name: "an alias as a number", yaml: "aliases: {opus: 5}", want: ".aliases.opus"},
		{name: "a limit as a number", yaml: "budgets: [{default: 25}]"},
		{name: "a limit with cents", yaml: "budgets: [{default: 2.5}]"},
		{name: "a limit in quotes", yaml: `budgets: [{default: "25"}]`},
		{name: "no limit", yaml: "budgets: [{default: unlimited}]"},
		{name: "a limit below nothing", yaml: "budgets: [{default: -1}]", want: ".budgets[0].default"},
		{name: "a limit in words", yaml: "budgets: [{default: plenty}]", want: ".budgets[0].default"},
		{name: "a duration", yaml: "failover: {timeout: 1m30s}"},
		{name: "a duration without a unit", yaml: "failover: {timeout: 90}", want: ".failover.timeout"},
		{name: "a duration in words", yaml: "failover: {timeout: soon}", want: ".failover.timeout"},
		{name: "a price", yaml: "upstreams: {a: {models: [{price: {input: 3, output: 15}}]}}"},
		{name: "no price", yaml: "upstreams: {a: {models: [{price: free}]}}"},
		{name: "a price in words", yaml: "upstreams: {a: {models: [{price: cheap}]}}", want: ".upstreams.a.models[0].price"},
		{name: "a percentage", yaml: "upstreams: {a: {discount: 12.5%}}"},
		{name: "a percentage as a number", yaml: "upstreams: {a: {discount: 12.5}}", want: ".discount"},
		{name: "a percentage above all", yaml: "upstreams: {a: {discount: 120%}}", want: ".discount"},
		{name: "a variable for a number", yaml: `upstreams: {a: {models: [{price: {input: 3, output: "${OUTPUT:-15}"}}]}}`},
		{name: "a variable for a duration, a limit, a percentage and a listed value", yaml: `{failover: {timeout: "${WAIT}"}, budgets: [{default: "${LIMIT:-25}"}], upstreams: {a: {discount: "${DISCOUNT}", type: "${KIND:-mock}"}}}`},
		{name: "text for a number", yaml: "upstreams: {a: {models: [{price: {input: three, output: 15}}]}}", want: ".input"},
		{name: "a value that is not listed", yaml: "upstreams: {a: {type: carrier-pigeon}}", want: ".upstreams.a.type"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var value any
			if decodeErr := yaml.Unmarshal([]byte(tc.yaml), &value); decodeErr != nil {
				t.Fatal(decodeErr)
			}

			found := problems("", value, described)

			switch {
			case tc.want == "" && len(found) > 0:
				t.Errorf("the schema refuses it: %v", found)
			case tc.want != "" && (len(found) == 0 || !strings.Contains(found[0], tc.want)):
				t.Errorf("problems = %v, want one at %s", found, tc.want)
			}
		})
	}
}

// problems checks a value against the part of JSON Schema that this
// package writes: types, properties, lists, maps, choices, constants,
// allowed values, patterns and a minimum. A key without a value is fine
// everywhere, as it is for the loader.
func problems(where string, value any, described schema.Object) []string {
	if value == nil {
		return nil
	}

	if choices, hasChoices := described["oneOf"].([]schema.Object); hasChoices {
		return chosen(where, value, choices)
	}

	var found []string

	if wrong := mistyped(value, described); wrong != "" {
		return []string{where + " " + wrong}
	}

	switch value := value.(type) {
	case map[string]any:
		properties, _ := described["properties"].(schema.Object)
		others, isMap := described["additionalProperties"].(schema.Object)

		for _, key := range slices.Sorted(maps.Keys(value)) {
			known, exists := properties[key].(schema.Object)

			switch {
			case exists:
			case isMap:
				known = others
			case described["additionalProperties"] == false:
				found = append(found, where+"."+key+" is not in the schema")

				continue
			}

			found = append(found, problems(where+"."+key, value[key], known)...)
		}
	case []any:
		items, _ := described["items"].(schema.Object)
		for index, inner := range value {
			found = append(found, problems(fmt.Sprintf("%s[%d]", where, index), inner, items)...)
		}
	}

	return found
}

// chosen wants a value to fit exactly one of the choices. It reports the
// problems of the choice that fits the value's kind best.
func chosen(where string, value any, choices []schema.Object) []string {
	fits := 0

	var closest []string

	for _, choice := range choices {
		found := problems(where, value, choice)
		if len(found) == 0 {
			fits++

			continue
		}

		if closest == nil || mistyped(value, choice) == "" {
			closest = found
		}
	}

	switch {
	case fits == 1:
		return nil
	case fits > 1:
		return []string{fmt.Sprintf("%s fits %d of the choices, and should fit one", where, fits)}
	default:
		return closest
	}
}

// mistyped says what is wrong with a value itself, its members aside.
func mistyped(value any, described schema.Object) string {
	if constant, isConstant := described["const"]; isConstant && value != constant {
		return fmt.Sprintf("is %v and not %v", value, constant)
	}

	if kinds := kindsOf(described); len(kinds) > 0 && !slices.Contains(kinds, kindOf(value)) && (kindOf(value) != "integer" || !slices.Contains(kinds, "number")) {
		return fmt.Sprintf("is %s, and the schema wants %s", kindOf(value), strings.Join(kinds, " or "))
	}

	if allowed, listed := described["enum"].([]string); listed {
		if text, isText := value.(string); isText && !slices.Contains(allowed, text) {
			return fmt.Sprintf("is %q, which is none of %v", text, allowed)
		}
	}

	if pattern, hasPattern := described["pattern"].(string); hasPattern {
		if text, isText := value.(string); isText && !regexp.MustCompile(pattern).MatchString(text) {
			return fmt.Sprintf("is %q, which doesn't have the form %s", text, pattern)
		}
	}

	if least, hasLeast := described["minimum"].(int); hasLeast && number(value) < float64(least) {
		return fmt.Sprintf("is %v, below %d", value, least)
	}

	return ""
}

func kindsOf(described schema.Object) []string {
	switch kinds := described["type"].(type) {
	case string:
		return []string{kinds}
	case []string:
		return kinds
	}

	return nil
}

func kindOf(value any) string {
	switch value.(type) {
	case map[string]any:
		return "object"
	case []any:
		return "array"
	case string:
		return "string"
	case bool:
		return "boolean"
	case int, int64, uint64:
		return "integer"
	case float64:
		return "number"
	}

	return fmt.Sprintf("%T", value)
}

func number(value any) float64 {
	switch value := value.(type) {
	case int:
		return float64(value)
	case float64:
		return value
	}

	return 0
}
