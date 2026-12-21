package intercept

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/protocol/scan"
	"github.com/spechtlabs/ai-gateway/pkg/translate/wire"
	"github.com/spechtlabs/ai-gateway/pkg/websearch"
)

// bytesPerToken turns the client's limit for the output into a length. Text
// in English has about four, and other languages have fewer.
const bytesPerToken = 3

// Commands are what Codex asks for when it searches the web by itself.
type Commands struct {
	queries  []command
	settings Settings
	longest  int

	// others are the names of the commands that only OpenAI's own service
	// has, such as `open` and `weather`.
	others []string
}

// command is one query with its own limits.
type command struct {
	text    string
	domains []string
	days    int64
}

// answered is a query with what became of it.
type answered struct {
	query   command
	text    string
	problem humane.Error
}

// ParseCommands reads a request like the one of SearchRequest in
// codex-rs/codex-api/src/search.rs of github.com/openai/codex.
func ParseCommands(object scan.Object) (Commands, humane.Error) {
	settings := hostedSettings(object.Get("settings"))
	if problem := settings.checkDomains(); problem != nil {
		return Commands{}, problem
	}

	if settings.MaxResults == 0 {
		settings.MaxResults = defaultMaxResults
	}

	commands := Commands{settings: settings, longest: int(object.Get("max_output_tokens").Int()) * bytesPerToken}

	object.Get("commands").ForEach(func(name, value gjson.Result) bool {
		switch name.String() {
		case "search_query", "literature_search_query":
			for _, query := range value.Array() {
				if text := shorten(strings.Join(strings.Fields(query.Get("q").String()), " "), maxQuery); text != "" {
					commands.queries = append(commands.queries, command{text: text, domains: texts(query.Get("domains")), days: query.Get("recency").Int()})
				}
			}
		case "response_length":
		default:
			if len(value.Array()) > 0 {
				commands.others = append(commands.others, name.String())
			}
		}

		return true
	})

	return commands, nil
}

// Count returns how many searches the commands need, at most limit.
func (commands Commands) Count(limit int) int {
	return min(len(commands.queries), limit)
}

// Findings are what became of the commands.
type Findings struct {
	// Output is the text for the model.
	Output string

	// Searches is how many worked, and Failures says why others didn't.
	Searches int
	Failures []humane.Error
}

// Body returns the answer for Codex.
func (findings Findings) Body() []byte {
	writer := wire.NewWriter(len(findings.Output) + 64)
	writer.Object()
	writer.Text("output", findings.Output)
	writer.EndObject()

	return writer.Bytes()
}

// Look runs the queries of the commands at the same time, at most limit of
// them. The text says what didn't work, so that the model can go on.
func (interceptor *Interceptor) Look(ctx context.Context, commands Commands, limit int, now time.Time) Findings {
	count := commands.Count(limit)
	answers := make([]answered, count)

	var group sync.WaitGroup

	for index := range answers {
		answers[index].query = commands.queries[index]
		answer := &answers[index]

		group.Go(func() { answer.text, answer.problem = interceptor.look(ctx, answer.query, commands.settings, now) })
	}

	group.Wait()

	found, parts := Findings{}, make([]string, 0, count+2)

	for _, answer := range answers {
		parts = append(parts, answer.text)

		if answer.problem != nil {
			found.Failures = append(found.Failures, answer.problem)
		} else {
			found.Searches++
		}
	}

	if skipped := len(commands.queries) - count; skipped > 0 {
		parts = append(parts, "Some queries were not run, because there were too many at once. Ask again with fewer.")
	}

	if len(commands.others) > 0 {
		parts = append(parts, "Not available here: "+strings.Join(commands.others, ", ")+". Only `search_query` works, and its results have the text of the pages. Use it instead.")
	}

	if len(parts) == 0 {
		parts = append(parts, "There was nothing to search for. Use `search_query`.")
	}

	found.Output = strings.Join(parts, "\n\n")
	if commands.longest > 0 {
		found.Output = shorten(found.Output, commands.longest)
	}

	return found
}

// look runs one query and describes what it found.
func (interceptor *Interceptor) look(ctx context.Context, query command, settings Settings, now time.Time) (string, humane.Error) {
	wanted := settings.MaxResults
	if len(settings.AllowedDomains)+len(settings.BlockedDomains)+len(query.domains) > 0 || query.days > 0 {
		wanted = max(wanted, filteredResults)
	}

	title := "Results for " + wire.Quote(query.text) + ":\n\n"

	pages, searchErr := interceptor.searcher.Search(ctx, websearch.Query{Text: query.text, MaxResults: wanted})
	if searchErr != nil {
		return title + "The search failed. Try again later.", searchErr
	}

	if query.days > 0 {
		oldest := now.AddDate(0, 0, -int(min(query.days, 36500)))
		pages = slices.DeleteFunc(pages, func(page websearch.Result) bool { return isOlder(page.Published, oldest) })
	}

	pages = filter(pages, Settings{AllowedDomains: query.domains}, len(pages))
	pages = filter(pages, settings, settings.MaxResults)

	if len(pages) == 0 {
		return title + "Nothing was found.", nil
	}

	texts := make([]string, 0, len(pages))

	for _, page := range pages {
		page = clean(page)
		texts = append(texts, describe(page)+"\n\n"+page.Text)
	}

	return title + strings.Join(texts, "\n\n"), nil
}

// isOlder reports whether a page is from before a day. A page without a
// date that can be read stays.
func isOlder(published string, oldest time.Time) bool {
	if len(published) < len(time.DateOnly) {
		return false
	}

	day, parseErr := time.Parse(time.DateOnly, published[:len(time.DateOnly)])

	return parseErr == nil && day.Before(oldest.Truncate(24*time.Hour))
}
