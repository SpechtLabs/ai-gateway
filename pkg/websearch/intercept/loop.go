package intercept

import (
	"context"
	"io"
	"strings"
	"sync"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/protocol/scan"
	"github.com/spechtlabs/ai-gateway/pkg/websearch"
)

const (
	// maxQuery is the longest query in characters that is searched for.
	// AgentCore accepts no more. Models don't always follow the description.
	maxQuery = 200

	// hardLimit bounds the searches of a request without any other limit.
	hardLimit = 20

	// filteredResults is how many pages are asked for when some are going
	// to be dropped. It is the most AgentCore returns.
	filteredResults = 25

	// maxRefused is how many answers may ask for searches beyond the limit.
	// After that the model has to answer without tools.
	maxRefused = 2

	stopToolUse = "tool_use"
	stopEndTurn = "end_turn"
)

// loop carries out one Turn.
type loop struct {
	turn       Turn
	searcher   websearch.Searcher
	maxResults int
	output     io.Writer
	answer     *Answer

	// body is what the latest call was sent.
	body []byte

	// limit is how many more searches may run.
	limit int

	// refused counts the answers with a search beyond the limit.
	refused int

	// final is set once the model was told to answer without tools.
	final bool

	// total adds up the tokens of the calls before the current one.
	total counts
}

// round is one answer of the model.
type round struct {
	// blocks, or items, are in the client's form, with the results at the end
	// once the searches ran.
	blocks []string

	// searches are the calls of the web search, in order.
	searches []search

	// places are the indexes of the searches in blocks. Only Responses needs
	// them, where a search and its results aren't one next to the other.
	places []int

	// clientTools is set if the model also called a tool of the client.
	clientTools bool

	// stop is the stop reason.
	stop string

	// usage is what the call used.
	usage counts
}

// search is one call of the tool.
type search struct {
	// id is the model's ID.
	id string

	// input is the model's input. It is not JSON if the answer was cut off.
	input string
}

func limitOf(turn Turn) int {
	limit := hardLimit
	if turn.MaxUses > 0 {
		limit = turn.MaxUses
	}

	if turn.Settings.MaxUses > 0 {
		limit = min(limit, max(0, turn.Settings.MaxUses-turn.Settings.Used))
	}

	return limit
}

// run returns an error for an answer that broke off.
func (loop *loop) run(ctx context.Context) humane.Error {
	isResponses := loop.turn.Format == protocol.FormatResponses

	switch {
	case isResponses && loop.turn.Stream:
		return loop.responsesStream(ctx)
	case isResponses:
		return loop.responsesWhole(ctx)
	case loop.turn.Stream:
		return loop.stream(ctx)
	default:
		return loop.whole(ctx)
	}
}

// guard closes the body when the context ends, which wakes up a Read. The
// returned function ends that and closes the body itself.
func guard(ctx context.Context, body io.ReadCloser) func() {
	stop := context.AfterFunc(ctx, func() { _ = body.Close() })

	return func() {
		stop()

		_ = body.Close()
	}
}

// finding is what became of one search.
type finding struct {
	// pages are what it found.
	pages []websearch.Result

	// code says why it didn't run or work. It is empty if it did.
	code string
}

// search runs the searches of a round and adds their result blocks. Every
// call gets one.
func (loop *loop) search(ctx context.Context, current *round) []string {
	blocks := make([]string, len(current.searches))

	for index, found := range loop.lookup(ctx, current) {
		if id := current.searches[index].id; found.code != "" {
			blocks[index] = errorBlock(id, found.code)
		} else {
			blocks[index] = resultBlock(id, found.pages)
		}
	}

	current.blocks = append(current.blocks, blocks...)

	return blocks
}

// lookup runs the searches of a round at the same time.
func (loop *loop) lookup(ctx context.Context, current *round) []finding {
	findings := make([]finding, len(current.searches))
	problems := make([]humane.Error, len(current.searches))
	beyond := false

	var group sync.WaitGroup

	for index, asked := range current.searches {
		switch query := queryOf(asked.input); {
		case current.stop != stopToolUse:
			// The answer was cut off, and the call may be incomplete.
			findings[index].code = codeUnavailable
		case loop.limit == 0:
			findings[index].code = codeMaxUses
			beyond = true
		case query == "":
			loop.limit--
			findings[index].code = codeInvalidInput
		default:
			loop.limit--

			found := func(result finding, problem humane.Error) { findings[index], problems[index] = result, problem }

			group.Go(func() { found(loop.find(ctx, query)) })
		}
	}

	group.Wait()

	for _, problem := range problems {
		if problem != nil {
			loop.answer.failures = append(loop.answer.failures, problem)
		}
	}

	if beyond {
		loop.refused++
	}

	return findings
}

// find runs one search.
func (loop *loop) find(ctx context.Context, query string) (finding, humane.Error) {
	settings, wanted := loop.turn.Settings, loop.maxResults
	if len(settings.AllowedDomains)+len(settings.BlockedDomains) > 0 {
		wanted = max(wanted, filteredResults)
	}

	pages, searchErr := loop.searcher.Search(ctx, websearch.Query{Text: query, MaxResults: wanted})
	if searchErr != nil {
		return finding{code: codeUnavailable}, searchErr
	}

	loop.answer.searches.Add(1)

	return finding{pages: filter(pages, settings, loop.maxResults)}, nil
}

// queryOf returns the text to search for, or nothing if the input has none.
func queryOf(input string) string {
	if !scan.Valid([]byte(input)) {
		return ""
	}

	query := gjson.Parse(input).Get("query")
	if query.Type != gjson.String {
		return ""
	}

	return shorten(strings.Join(strings.Fields(query.String()), " "), maxQuery)
}

// goesOn reports whether the model has to be called again.
func (loop *loop) goesOn(current *round) bool {
	return len(current.searches) > 0 && current.stop == stopToolUse && !current.clientTools && !loop.final
}

// next calls the model again, with its own answer and the results.
func (loop *loop) next(ctx context.Context, current *round) (io.ReadCloser, humane.Error) {
	const advice = "Report this as a bug."

	object, parseErr := scan.Parse(loop.body)
	if parseErr != nil {
		return nil, humane.Wrap(parseErr, "The request can't be continued after a web search.", advice)
	}

	messages := object.Get("messages")
	if !messages.IsArray() {
		return nil, humane.New("The request has no list of messages to continue.", "Send `messages` as an array.")
	}

	blocks := gjson.Parse("[" + strings.Join(current.blocks, ",") + "]").Array()
	added, pending := split(blocks, nil)
	added = append(added, messageOf(roleUser, pending))

	before := strings.TrimRight(messages.Raw[:len(messages.Raw)-1], " \t\r\n")
	if !strings.HasSuffix(before, "[") {
		before += ","
	}

	changes := []scan.Change{{Name: "messages", Raw: before + strings.Join(added, ",") + "]"}}
	if choice := loop.toolChoice(object.Get("tool_choice")); choice != "" {
		changes = append(changes, scan.Change{Name: "tool_choice", Raw: choice})
	}

	loop.body = object.Edit(changes...)

	following, callErr := loop.turn.Call(ctx, loop.body)
	if callErr != nil {
		return nil, humane.Wrap(callErr, "The model could not go on after a web search.", "Try again.")
	}

	return following, nil
}

// toolChoice returns the choice for the next call, or nothing to keep it. A
// choice that forces a tool has been obeyed: kept, it would force searches
// until the limit. Once the model keeps on asking beyond the limit, it gets
// no choice.
func (loop *loop) toolChoice(choice gjson.Result) string {
	if loop.refused >= maxRefused {
		loop.final = true

		return `{"type":"none"}`
	}

	if kind := choice.Get("type").String(); kind != "any" && kind != "tool" {
		return ""
	}

	if choice.Get("disable_parallel_tool_use").Bool() {
		return `{"type":"auto","disable_parallel_tool_use":true}`
	}

	return `{"type":"auto"}`
}
