package scan_test

import (
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/protocol/scan"
)

func TestRemoval(t *testing.T) {
	t.Parallel()

	cases := []struct{ name, body, path, want string }{
		{name: "top level", body: `{"a":1,"reasoning_effort":"high","b":2}`, path: "reasoning_effort", want: `{"a":1,"b":2}`},
		{name: "nested", body: `{"a":1,"reasoning":{"effort":"high","summary":"auto"}}`, path: "reasoning.effort", want: `{"a":1,"reasoning":{"summary":"auto"}}`},
		{name: "the only one", body: `{"reasoning": {"effort":"high"}}`, path: "reasoning.effort", want: `{"reasoning": {}}`},
		{name: "missing", body: `{"reasoning":{"summary":"auto"}}`, path: "reasoning.effort"},
		{name: "missing parent", body: `{"a":1}`, path: "reasoning.effort"},
		{name: "not an object", body: `{"reasoning":"effort"}`, path: "reasoning.effort"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			object, parseErr := scan.Parse([]byte(tc.body))
			if parseErr != nil {
				t.Fatal(parseErr.Display())
			}

			change, found := object.Removal(tc.path)
			if found != (tc.want != "") {
				t.Fatalf("found = %v", found)
			}

			if got := string(object.Edit(change)); found && got != tc.want {
				t.Errorf("got  %s\nwant %s", got, tc.want)
			}
		})
	}
}
