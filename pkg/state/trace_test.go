package state_test

import (
	"fmt"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// TestReasonsAreDocumented compares the codes and their sentences with the
// table in the documentation, so that the web UI, the API and the page say
// the same.
func TestReasonsAreDocumented(t *testing.T) {
	t.Parallel()

	source, sourceErr := os.ReadFile("trace.go")
	if sourceErr != nil {
		t.Fatal(sourceErr)
	}

	constants := regexp.MustCompile(`(?m)^\tReason\w+ +ReasonCode = "([a-z_]+)"$`).FindAllSubmatch(source, -1)

	declared := make([]string, 0, len(constants))
	for _, constant := range constants {
		declared = append(declared, string(constant[1]))
	}

	meanings := state.ReasonCodes()

	known := make([]string, 0, len(meanings))
	for _, code := range slices.Sorted(maps.Keys(meanings)) {
		known = append(known, string(code))
	}

	slices.Sort(declared)

	if !slices.Equal(declared, known) {
		t.Fatalf("trace.go declares %v,\nand has sentences for %v", declared, known)
	}

	page, readErr := os.ReadFile("../../docs/understanding/request-path.md")
	if readErr != nil {
		t.Fatal(readErr)
	}

	documented := map[string]string{}
	for _, row := range regexp.MustCompile("(?m)^\\| `([a-z_]+)` \\| ([^|]+) \\|$").FindAllSubmatch(page, -1) {
		documented[string(row[1])] = strings.TrimSpace(string(row[2]))
	}

	var wrong []string

	for _, code := range known {
		if documented[code] != meanings[state.ReasonCode(code)] {
			wrong = append(wrong, fmt.Sprintf("| `%s` | %s |", code, meanings[state.ReasonCode(code)]))
		}
	}

	if len(wrong) > 0 || len(documented) != len(known) {
		t.Errorf("docs/understanding/request-path.md lists %d codes, the gateway has %d. These rows are missing or differ:\n%s", len(documented), len(known), strings.Join(wrong, "\n"))
	}
}

func TestSentence(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		reason state.Reason
		want   string
	}{
		{name: "a breaker with its time", reason: state.Reason{Code: state.ReasonBreaker, Since: 1_800_000_000}, want: "It is out after errors since 08:00:00 UTC."},
		{name: "a failure that moved the request", reason: state.Reason{Code: state.ReasonMoved, Detail: "rate_limit"}, want: "The request moved to another upstream after this failure (rate_limit)."},
		{name: "a translation", reason: state.Reason{Code: state.ReasonTranslated, Name: "responses", Detail: "messages"}, want: `The request was translated from "responses" to "messages", and the answer back.`},
		{name: "a count", reason: state.Reason{Code: state.ReasonMaxOutput, Number: 32000}, want: "The output limit was set to 32000 tokens, because the upstream's format needs one."},
		// A code of a newer version is shown as it is.
		{name: "an unknown code", reason: state.Reason{Code: "from_the_future"}, want: "from_the_future"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := tc.reason.Sentence(); got != tc.want {
				t.Errorf("Sentence() = %q, want %q", got, tc.want)
			}
		})
	}
}
