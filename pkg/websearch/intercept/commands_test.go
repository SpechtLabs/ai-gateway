package intercept_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/protocol/scan"
	"github.com/spechtlabs/ai-gateway/pkg/websearch"
	"github.com/spechtlabs/ai-gateway/pkg/websearch/intercept"
	"github.com/spechtlabs/ai-gateway/pkg/websearch/mocks"
)

// library finds the same three pages for every query, and fails for "down".
func library() *mocks.Searcher {
	return &mocks.Searcher{SearchFunc: func(_ context.Context, query websearch.Query) ([]websearch.Result, humane.Error) {
		if query.Text == "down" {
			return nil, humane.New("The search service is down.", "Try again.")
		}

		return []websearch.Result{
			{URL: "https://go.dev/blog", Title: "Blog", Text: "Text of " + query.Text, Published: "2026-12-20T10:00:00Z"},
			{URL: "https://old.example.com/", Title: "Old", Text: "An old page.", Published: "2020-01-01"},
			{URL: "https://example.com/undated", Text: "A page without a date."},
		}, nil
	}}
}

func TestLook(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)

	cases := []struct {
		name     string
		body     string
		searches int
		failures int
		has      []string
		hasNot   []string
	}{
		{
			name: "one query", body: `{"commands":{"search_query":[{"q":"  go \n release "}]}}`, searches: 1,
			has: []string{`Results for "go release":`, "Title: Blog\nAddress: https://go.dev/blog\nDate: 2026-12-20T10:00:00Z\n\nText of go release", "https://old.example.com/", "Title: https://example.com/undated"},
		},
		{name: "both kinds of queries", body: `{"commands":{"search_query":[{"q":"a"}],"literature_search_query":[{"q":"b"}]}}`, searches: 2, has: []string{"Text of a", "Text of b"}},
		{name: "more than the limit", body: `{"commands":{"search_query":[{"q":"a"},{"q":"b"},{"q":"c"},{"q":"d"}]}}`, searches: 3, has: []string{"Text of c", "Some queries were not run"}, hasNot: []string{"Text of d"}},
		{name: "recent pages", body: `{"commands":{"search_query":[{"q":"a","recency":7}]}}`, searches: 1, has: []string{"go.dev", "undated"}, hasNot: []string{"old.example.com"}},
		{name: "domains of the query", body: `{"commands":{"search_query":[{"q":"a","domains":["go.dev"]}]}}`, searches: 1, has: []string{"go.dev"}, hasNot: []string{"example.com"}},
		{name: "domains of the settings", body: `{"commands":{"search_query":[{"q":"a"}]},"settings":{"filters":{"blocked_domains":["go.dev"]}}}`, searches: 1, has: []string{"old.example.com"}, hasNot: []string{"go.dev"}},
		{name: "both kinds of domains", body: `{"commands":{"search_query":[{"q":"a","domains":["go.dev"]}]},"settings":{"filters":{"allowed_domains":["example.com"]}}}`, searches: 1, has: []string{"Nothing was found."}},
		{name: "a query fails", body: `{"commands":{"search_query":[{"q":"down"},{"q":"a"}]}}`, searches: 1, failures: 1, has: []string{"The search failed.", "Text of a"}, hasNot: []string{"service is down"}},
		{name: "what only OpenAI has", body: `{"commands":{"open":[{"ref_id":"turn0search0"}],"weather":[{"location":"Bonn"}],"finance":[],"response_length":"long"}}`, has: []string{"Not available here: open, weather."}, hasNot: []string{"finance", "response_length"}},
		{name: "nothing", body: `{"commands":{}}`, has: []string{"nothing to search for"}},
		{name: "an empty query", body: `{"commands":{"search_query":[{"q":" "}]}}`, has: []string{"nothing to search for"}},
		{name: "a short answer", body: `{"commands":{"search_query":[{"q":"a"}]},"max_output_tokens":10}`, searches: 1, has: []string{"Results"}, hasNot: []string{"Text of a"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			object, parseErr := scan.Parse([]byte(tc.body))
			if parseErr != nil {
				t.Fatal(parseErr.Display())
			}

			commands, problem := intercept.ParseCommands(object)
			if problem != nil {
				t.Fatal(problem.Display())
			}

			found := intercept.New(library()).Look(t.Context(), commands, 3, now)
			if found.Searches != tc.searches || len(found.Failures) != tc.failures {
				t.Errorf("%d searches and %d failures, want %d and %d", found.Searches, len(found.Failures), tc.searches, tc.failures)
			}

			output := gjson.GetBytes(found.Body(), "output").String()
			missing := func(part string) bool { return !strings.Contains(output, part) }

			if slices.ContainsFunc(tc.has, missing) || !slices.Equal(slices.DeleteFunc(slices.Clone(tc.hasNot), missing), nil) {
				t.Errorf("output = %s\nwant %q and not %q", output, tc.has, tc.hasNot)
			}
		})
	}
}

func TestParseCommandsRefusesBadDomains(t *testing.T) {
	t.Parallel()

	object, parseErr := scan.Parse([]byte(`{"settings":{"filters":{"allowed_domains":["https://go.dev"]}}}`))
	if parseErr != nil {
		t.Fatal(parseErr.Display())
	}

	if _, problem := intercept.ParseCommands(object); problem == nil {
		t.Error("a domain with a scheme was accepted")
	}
}

func BenchmarkLook(b *testing.B) {
	page := websearch.Result{URL: "https://example.com/", Title: "Page", Text: strings.Repeat("A sentence of a page. ", 200)}
	searcher := &mocks.Searcher{SearchFunc: func(context.Context, websearch.Query) ([]websearch.Result, humane.Error) {
		return slices.Repeat([]websearch.Result{page}, 10), nil
	}}

	object, parseErr := scan.Parse([]byte(`{"commands":{"search_query":[{"q":"a"},{"q":"b"}]}}`))
	if parseErr != nil {
		b.Fatal(parseErr.Display())
	}

	b.ReportAllocs()

	for b.Loop() {
		commands, _ := intercept.ParseCommands(object)
		intercept.New(searcher).Look(b.Context(), commands, 5, time.Time{}).Body()
	}
}
