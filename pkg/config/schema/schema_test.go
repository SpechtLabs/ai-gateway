package schema_test

import (
	"fmt"
	"os"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/spechtlabs/ai-gateway/pkg/config/schema"
)

// Editors must accept every key of the example, or people stop trusting
// the red lines.
func TestExampleFits(t *testing.T) {
	t.Parallel()

	for _, path := range []string{"../../../docs/config.example.yaml", "../../../deploy/local/aigw.yaml"} {
		content, readErr := os.ReadFile(path)
		if readErr != nil {
			t.Fatal(readErr)
		}

		var value any
		if decodeErr := yaml.Unmarshal(content, &value); decodeErr != nil {
			t.Fatal(decodeErr)
		}

		for _, problem := range unknown("", value, schema.New()) {
			t.Errorf("%s: %s", path, problem)
		}
	}
}

// unknown lists keys that the schema doesn't have.
func unknown(where string, value any, described schema.Object) []string {
	if choices, hasChoices := described["anyOf"].([]schema.Object); hasChoices {
		described = choices[0]
	}

	// An empty schema allows anything, such as in `metadata`.
	if len(described) == 0 {
		return nil
	}

	var found []string

	switch value := value.(type) {
	case map[string]any:
		properties, _ := described["properties"].(schema.Object)
		others, isMap := described["additionalProperties"].(schema.Object)

		for key, inner := range value {
			known, exists := properties[key].(schema.Object)
			if !exists && !isMap {
				found = append(found, where+"."+key+" is not in the schema")

				continue
			}

			if !exists {
				known = others
			}

			found = append(found, unknown(where+"."+key, inner, known)...)
		}
	case []any:
		items, _ := described["items"].(schema.Object)
		for index, inner := range value {
			found = append(found, unknown(fmt.Sprintf("%s[%d]", where, index), inner, items)...)
		}
	}

	return found
}
