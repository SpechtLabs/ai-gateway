package endpoint

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestTheWordsOfAText(t *testing.T) {
	t.Parallel()

	cases := []struct{ name, text, want string }{
		{name: "lower case, split at what is no letter", text: "Create-Issue: now!", want: "create issue now"},
		{name: "snake case", text: "tracker_list_open_items", want: "tracker list open item"},
		{name: "camel case", text: "listPullRequests", want: "list pull request"},
		{name: "an abbreviation before a word", text: "HTTPServer parseURL", want: "http server parse url"},
		{name: "a digit stays with its word", text: "base64Encode v2 item3", want: "base64 encode v2 item3"},
		{name: "plurals", text: "queries issues boxes", want: "query issue boxe"},
		{name: "a word on ie and its plural are one word", text: "cookie cookies movie movies die", want: "cooky cooky movy movy die"},
		{name: "words that only look like plurals", text: "status access bus", want: "status access bus"},
		{name: "common words and single letters", text: "a list of the items in this x", want: "list item"},
		{name: "letters of other alphabets", text: "Größe ändern_Übersicht", want: "größe ändern übersicht"},
		{name: "bytes that are no text", text: "ok\xff\xfethen", want: "ok then"},
		{name: "nothing", text: " _-. ", want: ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var got []string

			for walking := (words{text: tc.text}); walking.next(); {
				got = append(got, string(walking.word))
			}

			if joined := strings.Join(got, " "); joined != tc.want {
				t.Errorf("got %q, want %q", joined, tc.want)
			}
		})
	}
}

// shelf is a small catalog with the kinds of tools that are easy to mix
// up.
func shelf(t testing.TB) []candidate {
	t.Helper()

	definitions := []struct{ key, definition string }{
		{key: "tracker", definition: `{"name":"create_issue","title":"Create an issue","description":"Opens a new issue in a project.","inputSchema":{"type":"object","properties":{"project":{"type":"string","description":"The key of the project."},"summary":{"type":"string"}}}}`},
		{key: "tracker", definition: `{"name":"list_issues","description":"Lists the issues of a project, the newest first.","inputSchema":{"type":"object","properties":{"project":{"type":"string"}}}}`},
		{key: "tracker", definition: `{"name":"addComment","description":"Adds a comment to an issue.","inputSchema":{"type":"object","properties":{"issueId":{"type":"string"},"body":{"type":"string","description":"The text of the comment, as Markdown."}}}}`},
		{key: "wiki", definition: `{"name":"search_pages","description":"Finds pages by their text. Pages can mention an issue.","inputSchema":{"type":"object","properties":{"query":{"type":"string"},"space":true}}}`},
		{key: "wiki", definition: `{"name":"create_page","description":"Writes a new page.","annotations":{"title":"New page"},"inputSchema":{"type":"object","properties":{"title":{"type":"string"},"markdown":{"type":"string"}}}}`},
		{key: "repo-host", definition: `{"name":"list_repositories","description":"Lists the repositories you can read."}`},
		{key: "repo-host", definition: `{"name":"get_file","description":"Reads one file of a repository at a commit.","inputSchema":{"type":"object","properties":{"path":{"type":"string"},"ref":{"type":"string","description":"A branch, a tag or a commit."}}}}`},
		{key: "chat", definition: `{"name":"post_message","description":"Sends a message to a channel.","inputSchema":{"type":"object","properties":{"channel":{"type":"string"},"text":{"type":"string"}}}}`},
		{key: "chat", definition: `{"description":"A tool without a name is no tool."}`},
		{key: "chat", definition: `not JSON`},
	}

	var candidates []candidate

	for _, tool := range definitions {
		if entry, named := candidateOf(tool.key, json.RawMessage(tool.definition)); named {
			candidates = append(candidates, entry)
		}
	}

	return candidates
}

func TestTheRankingOfTools(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name, query string
		limit       int
		want        string
	}{
		{name: "a word of the name before a word of the description", query: "issue", limit: 8, want: "tracker_create_issue tracker_list_issues tracker_addComment wiki_search_pages"},
		{
			// Fewer tools create than have to do with issues, so the
			// rarer word decides who is second.
			name: "both words before one", query: "create issue", limit: 3, want: "tracker_create_issue wiki_create_page tracker_list_issues",
		},
		{name: "the name of the server", query: "wiki", limit: 8, want: "wiki_create_page wiki_search_pages"},
		{name: "a server and what to do", query: "wiki search", limit: 1, want: "wiki_search_pages"},
		{name: "a name in camel case", query: "add comment", limit: 1, want: "tracker_addComment"},
		{name: "the query in camel case", query: "getFile", limit: 1, want: "repo-host_get_file"},
		{name: "the start of a word", query: "repo", limit: 8, want: "repo-host_list_repositories repo-host_get_file"},
		{name: "a title of the older revisions", query: "new page", limit: 1, want: "wiki_create_page"},
		{name: "the name of a parameter", query: "channel", limit: 8, want: "chat_post_message"},
		{name: "the description of a parameter", query: "branch or tag", limit: 8, want: "repo-host_get_file"},
		{name: "a whole sentence", query: "How do I send a message to the team?", limit: 2, want: "chat_post_message"},
		{name: "no word of any tool", query: "invoice", limit: 8, want: ""},
		{name: "only common words", query: "the of a", limit: 8, want: ""},
		{name: "no limit", query: "issue", limit: 0, want: ""},
		{name: "words past the end of what is read", query: strings.Repeat("x", maxQuery) + " issue", limit: 8, want: ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			candidates := shelf(t)

			var got []string
			for _, found := range rank(candidates, tc.query, tc.limit) {
				got = append(got, found.name)
			}

			if joined := strings.Join(got, " "); joined != tc.want {
				t.Errorf("got  %q\nwant %q", joined, tc.want)
			}

			// The order of the candidates doesn't decide the order of
			// the matches.
			turned := make([]candidate, 0, len(candidates))
			for _, entry := range slices.Backward(candidates) {
				turned = append(turned, entry)
			}

			var again []string
			for _, found := range rank(turned, tc.query, tc.limit) {
				again = append(again, found.name)
			}

			if strings.Join(again, " ") != strings.Join(got, " ") {
				t.Errorf("another order of the catalog gave %q", again)
			}
		})
	}
}

// many returns a catalog of the size a large installation has: servers
// with a few dozen tools each, with descriptions and parameters.
func many(count int) []json.RawMessage {
	verbs := []string{"create", "list", "get", "update", "delete", "search", "archive", "export", "assign", "close"}
	things := []string{"issue", "page", "repository", "message", "branch", "invoice", "calendarEvent", "dashboard", "alert", "document"}

	definitions := make([]json.RawMessage, 0, count)

	for index := range count {
		verb, thing := verbs[index%len(verbs)], things[(index/len(verbs))%len(things)]

		definitions = append(definitions, json.RawMessage(fmt.Sprintf(
			`{"name":"%s_%s_%d","title":"%s %s","description":"Lets you %s one %s of a workspace. It returns the %s with its fields, and fails if you have no access to it.",`+
				`"inputSchema":{"type":"object","properties":{"workspace":{"type":"string","description":"The key of the workspace."},`+
				`"%sId":{"type":"string","description":"Which %s to %s."},"limit":{"type":"integer","description":"How many entries to return at most."}},"required":["workspace"]}}`,
			verb, thing, index, verb, thing, verb, thing, thing, thing, thing, verb)))
	}

	return definitions
}

// BenchmarkToolSearch measures one search over 500 tools: reading the
// definitions, which every search does because the list is per person,
// and ranking alone.
func BenchmarkToolSearch(b *testing.B) {
	const (
		count = 500
		query = "export the invoices of a workspace"
	)

	definitions := many(count)
	read := func() []candidate {
		candidates := make([]candidate, 0, count)

		for index, definition := range definitions {
			if entry, named := candidateOf("server"+string(rune('a'+index%20)), definition); named {
				candidates = append(candidates, entry)
			}
		}

		return candidates
	}

	b.Run("read and rank", func(b *testing.B) {
		b.ReportAllocs()

		for b.Loop() {
			if len(rank(read(), query, defaultMatches)) != defaultMatches {
				b.Fatal("the search found too little")
			}
		}
	})

	b.Run("rank", func(b *testing.B) {
		candidates := read()

		b.ReportAllocs()

		for b.Loop() {
			if len(rank(candidates, query, defaultMatches)) != defaultMatches {
				b.Fatal("the search found too little")
			}
		}
	})
}
