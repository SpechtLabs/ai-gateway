package endpoint_test

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/gateway/execute"
	"github.com/spechtlabs/ai-gateway/pkg/metering/cost"
	"github.com/spechtlabs/ai-gateway/pkg/mockprovider"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/provider"
	"github.com/spechtlabs/ai-gateway/pkg/websearch"
	searchmocks "github.com/spechtlabs/ai-gateway/pkg/websearch/mocks"
)

const (
	foundText = "Go 1.27 came out in August."
	foundPage = "https://example.com/go"
)

// mocked answers the way the mock provider does, in any format.
func mocked(t *testing.T, name string) answerFunc {
	t.Helper()

	server, serverErr := mockprovider.New("http://issuer.example.com")
	if serverErr != nil {
		t.Fatal(serverErr)
	}

	paths := map[protocol.Format]string{protocol.FormatMessages: "/v1/messages", protocol.FormatResponses: "/v1/responses", protocol.FormatChat: "/v1/chat/completions"}
	handler := server.Handler()

	return func(ctx context.Context, call provider.Call) (*provider.Response, humane.Error) {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequestWithContext(ctx, http.MethodPost, "/"+name+paths[call.Format], bytes.NewReader(call.Body)))

		return &provider.Response{Status: recorder.Code, Header: recorder.Header(), Body: io.NopCloser(recorder.Body)}, nil
	}
}

// searching is a fleet whose model has one format at both upstreams, and no
// web search at either.
func searching(t *testing.T, format protocol.Format, first answerFunc) (*fleet, *searchmocks.Searcher) {
	t.Helper()

	searcher := &searchmocks.Searcher{SearchFunc: func(context.Context, websearch.Query) ([]websearch.Result, humane.Error) {
		return []websearch.Result{{URL: foundPage, Title: "Releases", Text: foundText}}, nil
	}}

	change := func(settings *config.Config) {
		settings.Models = append(settings.Models, config.Model{Name: "m"})

		for name := range settings.Upstreams {
			entry := priced("m", name+"-m")
			entry.Formats, entry.Capabilities.WebSearch = []string{string(format)}, new(bool)
			settings.Upstreams[name] = config.Upstream{Models: []config.UpstreamModel{entry}}
		}
	}

	return newFleet(first, mocked(t, "b"), change, execute.WithSearch(execute.Search{Searcher: searcher, MaxUses: 5, Price: 7})), searcher
}

// conversationOf returns the messages of a request, one after the other.
func conversationOf(body []byte) []string {
	var messages []string

	for _, name := range []string{"input", "messages"} {
		for _, message := range gjson.GetBytes(body, name).Array() {
			messages = append(messages, message.Raw)
		}
	}

	return messages
}

// eventsOf returns the data of all events of one type.
func eventsOf(stream, kind string) []gjson.Result {
	var found []gjson.Result

	for line := range strings.Lines(stream) {
		if data, isData := strings.CutPrefix(line, "data: "); isData && gjson.Get(data, "type").String() == kind {
			found = append(found, gjson.Parse(data))
		}
	}

	return found
}

// TestSearchEverywhere lets both kinds of agents search the web with a model
// in every format. The provider has no search in any of them.
func TestSearchEverywhere(t *testing.T) {
	t.Parallel()

	for _, format := range []protocol.Format{protocol.FormatMessages, protocol.FormatResponses, protocol.FormatChat} {
		t.Run("Codex with "+string(format), func(t *testing.T) {
			t.Parallel()

			fleet, searcher := searching(t, format, mocked(t, "a"))

			const tools = `"stream":true,"include":["reasoning.encrypted_content"],"tools":[{"type":"function","name":"read","parameters":{"type":"object"}},{"type":"web_search","external_web_access":false}]`

			first := `{"model":"m",` + tools + `,"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"What is new? [[search:go release]]"}]}]}`

			got := fleet.post(t.Context(), "/v1/responses", first)
			stream := got.Body.String()

			if got.Code != 200 || !strings.Contains(stream, `"response.web_search_call.searching"`) || len(eventsOf(stream, "response.completed")) != 1 || len(eventsOf(stream, "response.created")) != 1 {
				t.Fatalf("answer = %d %s", got.Code, stream)
			}

			if strings.Contains(stream, "search_web") || strings.Contains(stream, websearch.RoundPrefix) {
				t.Errorf("the client sees the gateway's own call or its unsealed results: %s", stream)
			}

			checkNumbers(t, stream)
			checkSearched(t, fleet, searcher)

			// The next turn repeats the items the way Codex does.
			second := []byte(first)
			kinds := make([]string, 0, 5)

			for _, event := range eventsOf(stream, "response.output_item.done") {
				item, _ := sjson.Delete(event.Get("item").Raw, "id")
				kinds = append(kinds, gjson.Get(item, "type").String())
				second, _ = sjson.SetRawBytes(second, "input.-1", []byte(item))
			}

			if at := slices.Index(kinds, "web_search_call"); at < 0 || kinds[at+1] != "reasoning" || kinds[len(kinds)-1] != "message" {
				t.Errorf("items = %q, want a search with its results after it, and an answer", kinds)
			}

			second, _ = sjson.SetRawBytes(second, "input.-1", []byte(`{"type":"message","role":"user","content":[{"type":"input_text","text":"Thanks."}]}`))
			checkNext(t, fleet, "/v1/responses", string(second))
		})

		t.Run("Claude Code with "+string(format), func(t *testing.T) {
			t.Parallel()

			fleet, searcher := searching(t, format, mocked(t, "a"))
			first := `{"model":"m","max_tokens":1000,"tools":[{"name":"Read","input_schema":{"type":"object"}},{"type":"web_search_20250305","name":"web_search"}],` +
				`"messages":[{"role":"user","content":"What is new? [[search:go release]]"}]}`

			streamed := fleet.post(t.Context(), "/v1/messages", strings.Replace(first, `{`, `{"stream":true,`, 1))
			if text := streamed.Body.String(); streamed.Code != 200 || !strings.Contains(text, `"web_search_tool_result"`) || !strings.Contains(text, foundPage) || len(eventsOf(text, "message_stop")) != 1 {
				t.Fatalf("stream = %d %s", streamed.Code, text)
			}

			checkSearched(t, fleet, searcher)

			fleet, _ = searching(t, format, mocked(t, "a"))

			got := fleet.post(t.Context(), "/v1/messages", first)
			content := gjson.Get(got.Body.String(), "content")

			if got.Code != 200 || content.Get(`#(type=="web_search_tool_result").content.0.url`).String() != foundPage || !strings.Contains(content.Get(`#(type=="text").text`).String(), foundText) {
				t.Fatalf("answer = %d %s", got.Code, got.Body)
			}

			second, _ := sjson.SetRaw(first, "messages.-1", `{"role":"assistant","content":`+content.Raw+`}`)
			second, _ = sjson.SetRaw(second, "messages.-1", `{"role":"user","content":"Thanks."}`)
			checkNext(t, fleet, "/v1/messages", second)
		})
	}
}

// checkNumbers makes sure that several calls look like one response.
func checkNumbers(t *testing.T, stream string) {
	t.Helper()

	next, opened := int64(0), []int64{}

	for line := range strings.Lines(stream) {
		data, isData := strings.CutPrefix(line, "data: ")
		if !isData {
			continue
		}

		if number := gjson.Get(data, "sequence_number").Int(); number != next {
			t.Fatalf("event %d has the number %d: %s", next, number, data)
		}

		next++

		if gjson.Get(data, "type").String() == "response.output_item.added" {
			opened = append(opened, gjson.Get(data, "output_index").Int())
		}
	}

	for index, position := range opened {
		if int(position) != index {
			t.Errorf("items have the indexes %d", opened)
		}
	}
}

func checkSearched(t *testing.T, fleet *fleet, searcher *searchmocks.Searcher) {
	t.Helper()

	if queries := searcher.Queries(); len(queries) != 1 || queries[0].Text != "go release" {
		t.Errorf("queries = %+v", queries)
	}

	calls := fleet.a.Calls()
	if len(calls) != 2 || !strings.Contains(string(calls[1].Body), foundText) {
		t.Fatalf("%d calls, want a second one with the results", len(calls))
	}

	if settled := fleet.store.Settlements()[0].Event; settled.Searches != 1 || settled.Attempts != 2 || len(settled.Dropped) > 0 && slices.Contains(settled.Dropped, "tools.web_search") {
		t.Errorf("event = %+v", settled)
	}
}

// checkNext sends the next turn: the model must see the conversation it saw
// before, also when the session moves to another provider.
func checkNext(t *testing.T, fleet *fleet, path, body string) {
	t.Helper()

	if got := fleet.post(t.Context(), path, body); got.Code != 200 {
		t.Fatalf("next answer = %d %s", got.Code, got.Body)
	}

	calls := fleet.a.Calls()
	before, after := conversationOf(calls[1].Body), conversationOf(calls[2].Body)

	if len(after) <= len(before) || !slices.EqualFunc(before, after[:len(before)], func(one, other string) bool { return withoutPoints(one) == withoutPoints(other) }) {
		t.Errorf("the conversation changed from\n%s\nto\n%s", strings.Join(before, "\n"), strings.Join(after, "\n"))
	}

	fleet.a.CallFunc = respond(503, "application/json", `{}`)

	if got := fleet.post(t.Context(), path, body); got.Code != 200 {
		t.Fatalf("answer after the move = %d %s", got.Code, got.Body)
	}

	if moved := string(fleet.b.Calls()[0].Body); !strings.Contains(moved, foundText) || strings.Contains(moved, "sealed") {
		t.Errorf("the results are lost at the other provider: %s", moved)
	}
}

// withoutPoints removes the cache point, which moves with the end of the
// conversation.
func withoutPoints(message string) string {
	return strings.ReplaceAll(message, `,"cache_control":{"type":"ephemeral"}`, "")
}

// TestStandaloneSearch sends the searches that Codex runs itself. They need
// no provider, and cost what the search service costs.
func TestStandaloneSearch(t *testing.T) {
	t.Parallel()

	const conversation = `"id":"s1","input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"What is new?"}]}]`

	cases := []struct {
		name     string
		path     string
		body     string
		without  bool
		fails    bool
		status   int
		has      string
		searches int
	}{
		{name: "two queries", body: `{"model":"m",` + conversation + `,"commands":{"search_query":[{"q":"go"},{"q":"release"}]}}`, status: 200, has: foundText, searches: 2},
		{name: "without v1", path: "/alpha/search", body: `{"model":"m","commands":{"search_query":[{"q":"go"}]}}`, status: 200, has: foundPage, searches: 1},
		{name: "a command of OpenAI", body: `{"model":"m","commands":{"open":[{"ref_id":"turn0search0"}]}}`, status: 200, has: "Not available here: open"},
		{name: "an unknown model", body: `{"model":"other","commands":{"search_query":[{"q":"go"}]}}`, status: 404},
		{name: "no model", body: `{"commands":{"search_query":[{"q":"go"}]}}`, status: 400},
		{name: "a bad domain", body: `{"model":"m","commands":{"search_query":[{"q":"go"}]},"settings":{"filters":{"allowed_domains":["https://go.dev"]}}}`, status: 400},
		{name: "no search service", body: `{"model":"m","commands":{"search_query":[{"q":"go"}]}}`, without: true, status: 400},
		{name: "the service is down", body: `{"model":"m","commands":{"search_query":[{"q":"go"}]}}`, fails: true, status: 502, has: "The web search failed."},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			never := func(context.Context, provider.Call) (*provider.Response, humane.Error) {
				t.Error("a provider was called")

				return nil, humane.New("No provider.", "None.")
			}

			fleet, searcher := searching(t, protocol.FormatResponses, never)
			if tc.fails {
				searcher.SearchFunc = func(context.Context, websearch.Query) ([]websearch.Result, humane.Error) {
					return nil, humane.New("The index secret-name is down.", "Try again.")
				}
			}

			if tc.without {
				fleet = newFleet(never, never, func(settings *config.Config) {
					settings.Models = append(settings.Models, config.Model{Name: "m"})
					settings.Upstreams["a"] = config.Upstream{Models: []config.UpstreamModel{priced("m", "a-m")}}
				})
			}

			path := tc.path
			if path == "" {
				path = "/v1/alpha/search"
			}

			got := fleet.post(t.Context(), path, tc.body)
			if got.Code != tc.status || !strings.Contains(got.Body.String(), tc.has) || strings.Contains(got.Body.String(), "secret-name") {
				t.Fatalf("answer = %d %s, want %d with %q", got.Code, got.Body, tc.status, tc.has)
			}

			if tc.status != 200 {
				return
			}

			if !gjson.Get(got.Body.String(), "output").Exists() {
				t.Errorf("answer = %s, want the field `output` that Codex reads", got.Body)
			}

			event := fleet.store.Settlements()[0].Event
			if event.Searches != tc.searches || int(event.Cost) != 7*tc.searches || event.Status != 200 || event.Usage != (cost.Usage{}) {
				t.Errorf("event = %+v, want %d searches at 7 each and no tokens", event, tc.searches)
			}
		})
	}
}
