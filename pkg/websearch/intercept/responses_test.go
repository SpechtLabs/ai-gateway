package intercept_test

import (
	"context"
	"io"
	"strings"
	"testing"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/translate/ir"
	"github.com/spechtlabs/ai-gateway/pkg/websearch"
	"github.com/spechtlabs/ai-gateway/pkg/websearch/intercept"
)

// searchedRound is the item that holds the results of two searches.
func searchedRound() string {
	return `{"type":"reasoning","summary":[],"encrypted_content":"` + ir.Pack(websearch.RoundPrefix,
		`{"searches":[{"call_id":"c1","arguments":"{\"query\":\"a\"}","output":"A"},{"call_id":"c2","arguments":"{\"query\":\"b\"}","output":"B"}]}`) + `"}`
}

const (
	searchA = `{"type":"web_search_call","status":"completed","action":{"type":"search","query":"a"}}`
	searchB = `{"type":"web_search_call","status":"completed","action":{"type":"search","query":"b"}}`
	callA   = `{"type":"function_call","call_id":"c1","name":"search_web","arguments":"{\"query\":\"a\"}"}`
	callB   = `{"type":"function_call","call_id":"c2","name":"search_web","arguments":"{\"query\":\"b\"}"}`
	outputA = `{"type":"function_call_output","call_id":"c1","output":"A"}`
	outputB = `{"type":"function_call_output","call_id":"c2","output":"B"}`
	patch   = `{"type":"custom_tool_call","call_id":"p","name":"apply_patch","input":"x"}`
	hello   = `{"type":"message","role":"user","content":"Hi."}`
	lostA   = `{"type":"function_call","call_id":"call_search_0","name":"search_web","arguments":"{\"query\":\"a\"}"},` +
		`{"type":"function_call_output","call_id":"call_search_0","output":"The results of this search are no longer available. Search again if you need them."}`
)

func TestPrepareResponses(t *testing.T) {
	t.Parallel()

	claudes := `{"type":"reasoning","summary":[],"encrypted_content":"` + ir.Pack(ir.ClaudePrefix, `[{"type":"server_tool_use"}]`) + `"}`

	cases := []struct {
		name   string
		body   string
		native bool
		path   string
		want   string
		check  func(settings intercept.Settings) bool
	}{
		{name: "no search", body: `{"input":[` + hello + `]}`, path: "@this", want: `{"input":[` + hello + `]}`},
		{name: "the tool", body: `{"tools":[{"type":"web_search","external_web_access":false},{"type":"web_search_preview"},{"type":"function","name":"f"}]}`, path: "tools.#.name", want: `["search_web","f"]`},
		{name: "the tool stays at a provider that has it", native: true, body: `{"tools":[{"type":"web_search"}]}`, path: "tools", want: `[{"type":"web_search"}]`},
		{
			name: "the settings", path: "tools.0.type", want: `"function"`,
			body: `{"tools":[{"type":"web_search","search_context_size":"high","filters":{"allowed_domains":["go.dev"]},"user_location":{"type":"approximate","city":"Bonn"}}],"include":["web_search_call.action.sources"],"max_tool_calls":3}`,
			check: func(settings intercept.Settings) bool {
				return settings.MaxResults == 20 && settings.AllowedDomains[0] == "go.dev" && settings.UserLocation.City == "Bonn" && settings.Sources && settings.MaxUses == 3
			},
		},
		{name: "what only the provider's tool has", body: `{"tools":[{"type":"web_search"}],"include":["reasoning.encrypted_content","web_search_call.results"]}`, path: "include", want: `["reasoning.encrypted_content"]`},
		{name: "the limit of its calls", body: `{"tools":[{"type":"web_search"}],"max_tool_calls":3}`, path: "max_tool_calls", want: ""},
		{name: "the choice", body: `{"tools":[{"type":"web_search"}],"tool_choice":{"type":"web_search"}}`, path: "tool_choice", want: `{"type":"function","name":"search_web"}`},
		{
			name: "a list of choices", body: `{"tools":[{"type":"web_search"}],"tool_choice":{"type":"allowed_tools","mode":"required","tools":[{"type":"web_search"},{"type":"function","name":"f"}]}}`,
			path: "tool_choice.tools.#.name", want: `["search_web","f"]`,
		},
		{name: "earlier searches", body: `{"input":[` + hello + `,` + searchA + `,` + searchB + `,` + searchedRound() + `,` + hello + `]}`, path: "input", want: `[` + hello + `,` + callA + `,` + callB + `,` + outputA + `,` + outputB + `,` + hello + `]`},
		{name: "a call of the client between them", body: `{"input":[` + searchA + `,` + patch + `,` + searchB + `,` + searchedRound() + `]}`, path: "input", want: `[` + callA + `,` + patch + `,` + callB + `,` + outputA + `,` + outputB + `]`},
		{name: "own searches at a provider with a search", native: true, body: `{"input":[` + searchA + `,` + searchB + `,` + searchedRound() + `]}`, path: "input", want: `[` + callA + `,` + callB + `,` + outputA + `,` + outputB + `]`},
		{name: "the items of the searches are gone", body: `{"tools":[{"type":"web_search"}],"input":[` + searchB + `,` + searchedRound() + `]}`, path: "input", want: `[` + callB + `,` + callA + `,` + outputA + `,` + outputB + `]`},
		{name: "the results are gone", body: `{"input":[` + searchA + `]}`, path: "input", want: `[` + lostA + `]`},
		{name: "a search of the provider itself", native: true, body: `{"input":[` + searchA + `]}`, path: "input", want: `[` + searchA + `]`},
		{name: "a search of Claude's provider", body: `{"input":[` + claudes + `,` + searchA + `]}`, path: "input", want: `[` + claudes + `,` + searchA + `]`},
		{name: "a search without anything", body: `{"input":[{"type":"web_search_call"},` + hello + `]}`, path: "input", want: `[` + hello + `]`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got, settings, problem := intercept.Prepare(protocol.FormatResponses, []byte(tc.body), tc.native)
			if problem != nil {
				t.Fatal(problem.Display())
			}

			if found := gjson.GetBytes(got, tc.path).Raw; found != tc.want || !gjson.ValidBytes(got) {
				t.Errorf("%s = %s, want %s", tc.path, found, tc.want)
			}

			if tc.check != nil && !tc.check(settings) {
				t.Errorf("settings = %+v", settings)
			}
		})
	}

	if _, _, problem := intercept.Prepare(protocol.FormatResponses, []byte(`{"tools":[{"type":"web_search","filters":{"allowed_domains":["https://go.dev"]}}]}`), false); problem == nil {
		t.Error("a domain with a scheme was accepted")
	}
}

// event writes one event of a provider.
func event(kind, rest string) string {
	return "event: " + kind + "\ndata: {\"type\":\"" + kind + "\"," + rest + "}\n\n"
}

func done(index, item string) string {
	return event("response.output_item.added", `"output_index":`+index+`,"item":`+item) + event("response.output_item.done", `"output_index":`+index+`,"item":`+item)
}

func ended(status, output string) string {
	return event("response."+status, `"response":{"id":"r","status":"`+status+`","output":[`+output+`],"usage":{"input_tokens":100,"output_tokens":10,"total_tokens":110,"output_tokens_details":{"reasoning_tokens":4}}}`)
}

func calling(id, query string) string {
	return `{"type":"function_call","id":"fc_` + id + `","call_id":"` + id + `","name":"search_web","arguments":"{\"query\":\"` + query + `\"}","status":"completed"}`
}

const said = `{"type":"message","id":"m","role":"assistant","content":[{"type":"output_text","text":"Done."}]}`

func TestRunResponses(t *testing.T) {
	t.Parallel()

	reasoned := `{"type":"reasoning","id":"rs_1","summary":[],"encrypted_content":"E"}`
	bare := `{"type":"reasoning","id":"rs_2","summary":[]}`
	begun := event("response.created", `"response":{"id":"r"}`)

	cases := []struct {
		name string
		// calls are the answers of the provider: the items, and how each ends.
		calls [][]string
		ends  []string
		// want are the types of the items that the client gets.
		want     string
		searches int
		// next is what the last call added to the conversation.
		next   string
		choice string
		body   string
	}{
		{name: "no search", calls: [][]string{{said}}, want: "message", next: ""},
		{name: "one search", calls: [][]string{{reasoned, calling("c1", "go")}, {said}}, want: "reasoning web_search_call reasoning message", searches: 1, next: "message reasoning function_call function_call_output"},
		{name: "two at once", calls: [][]string{{calling("c1", "go"), calling("c2", "rust")}, {said}}, want: "web_search_call web_search_call reasoning message", searches: 2, next: "message function_call function_call function_call_output function_call_output"},
		{name: "two rounds", calls: [][]string{{calling("c1", "go")}, {calling("c2", "rust")}, {said}}, want: "web_search_call reasoning web_search_call reasoning message", searches: 2, next: "message function_call function_call_output function_call function_call_output"},
		{name: "with a call of the client", calls: [][]string{{calling("c1", "go"), patch}}, want: "web_search_call custom_tool_call reasoning", searches: 1},
		{name: "reasoning without its content", calls: [][]string{{bare, calling("c1", "go")}, {said}}, want: "reasoning web_search_call reasoning message", searches: 1, next: "message function_call function_call_output"},
		{name: "a failing search", calls: [][]string{{calling("c1", "failing")}, {said}}, want: "web_search_call reasoning message", next: "message function_call function_call_output"},
		{name: "cut off", calls: [][]string{{calling("c1", "go")}}, ends: []string{"incomplete"}, want: "web_search_call reasoning"},
		{name: "a forced search is forced once", body: `,"tool_choice":{"type":"web_search"}`, calls: [][]string{{calling("c1", "go")}, {said}}, want: "web_search_call reasoning message", searches: 1, next: "message function_call function_call_output", choice: `"auto"`},
		{
			name: "beyond the limit", body: `,"max_tool_calls":1`, calls: [][]string{{calling("c1", "go")}, {calling("c2", "go")}, {calling("c3", "go")}, {said}}, searches: 1, choice: `"none"`,
			want: "web_search_call reasoning web_search_call reasoning web_search_call reasoning message",
			next: "message function_call function_call_output function_call function_call_output function_call function_call_output",
		},
	}

	for _, tc := range cases {
		for _, stream := range []bool{true, false} {
			t.Run(tc.name+map[bool]string{true: ", stream", false: ", whole"}[stream], func(t *testing.T) {
				t.Parallel()

				provider := &upstream{chunk: 7}

				for number, items := range tc.calls {
					status := "completed"
					if number < len(tc.ends) {
						status = tc.ends[number]
					}

					text := begun
					for index, item := range items {
						text += done(string(rune('0'+index)), item)
					}

					if text += ended(status, strings.Join(items, ",")); !stream {
						text = gjson.Get(text[strings.LastIndex(text, "data: ")+6:], "response").Raw
					}

					provider.answers = append(provider.answers, []byte(text))
				}

				body, settings, problem := intercept.Prepare(protocol.FormatResponses, []byte(`{"input":"Hi.","tools":[{"type":"web_search"}]`+tc.body+`}`), false)
				if problem != nil {
					t.Fatal(problem.Display())
				}

				answer := intercept.New(searcher()).Run(t.Context(), intercept.Turn{Format: protocol.FormatResponses, Body: body, First: provider.answer(), Stream: stream, Settings: settings, Call: provider.call})

				content, readErr := io.ReadAll(answer)
				if readErr != nil {
					t.Fatal(readErr)
				}

				response := gjson.ParseBytes(content)
				if stream {
					text := string(content)
					response = gjson.Get(text[strings.LastIndex(text, "data: ")+6:], "response")

					if strings.Count(text, `"response.created"`) != 1 || strings.Contains(text, "search_web") {
						t.Errorf("stream = %s", text)
					}
				}

				if got := kindsOf(response.Get("output")); got != tc.want {
					t.Errorf("items = %q, want %q", got, tc.want)
				}

				if answer.Searches() != tc.searches {
					t.Errorf("searches = %d, want %d", answer.Searches(), tc.searches)
				}

				// The input is what the last call had, the output what all wrote.
				if usage, rounds := response.Get("usage"), int64(len(tc.calls)); usage.Get("input_tokens").Int() != 100 || usage.Get("output_tokens").Int() != 10*rounds || usage.Get("total_tokens").Int() != 100+10*rounds {
					t.Errorf("usage = %s", usage.Raw)
				}

				if len(provider.bodies) != len(tc.calls)-1 {
					t.Fatalf("%d further calls, want %d", len(provider.bodies), len(tc.calls)-1)
				}

				if tc.next == "" {
					return
				}

				last := gjson.ParseBytes(provider.bodies[len(provider.bodies)-1])
				if got := kindsOf(last.Get("input")); got != tc.next {
					t.Errorf("conversation = %q, want %q", got, tc.next)
				}

				if got := last.Get("tool_choice").Raw; got != tc.choice {
					t.Errorf("choice = %s, want %s", got, tc.choice)
				}

				// The next request of the client gives the same conversation.
				again, _, _ := intercept.Prepare(protocol.FormatResponses, []byte(`{"input":[{"type":"message","role":"user","content":"Hi."},`+strings.Trim(response.Get("output").Raw, "[]")+`]}`), false)
				before, after := withoutReasoning(last.Get("input")), withoutReasoning(gjson.GetBytes(again, "input"))

				if len(after) < len(before) || strings.Join(after[:len(before)], "\n") != strings.Join(before, "\n") {
					t.Errorf("the conversation became\n%s\nit was\n%s", strings.Join(after, "\n"), strings.Join(before, "\n"))
				}
			})
		}
	}
}

// withoutReasoning returns the items that have to be the same. Reasoning
// loses its ID on the way, and all of it if there is nothing else in it.
func withoutReasoning(items gjson.Result) []string {
	var kept []string

	for _, item := range items.Array() {
		if item.Get("type").String() != "reasoning" {
			kept = append(kept, item.Raw)
		}
	}

	return kept
}

func kindsOf(items gjson.Result) string {
	kinds := make([]string, 0, len(items.Array()))

	for _, item := range items.Array() {
		kinds = append(kinds, item.Get("type").String())
	}

	return strings.Join(kinds, " ")
}

// A stream that breaks off or fails doesn't end like a good one.
func TestBrokenResponses(t *testing.T) {
	t.Parallel()

	cases := map[string]string{
		"failed":     event("response.failed", `"response":{"error":{"code":"server_error"}}`),
		"broken off": event("response.created", `"response":{"id":"r"}`) + done("0", calling("c1", "go")),
	}

	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			answer := intercept.New(searcher()).Run(t.Context(), intercept.Turn{
				Format: protocol.FormatResponses, First: io.NopCloser(strings.NewReader(content)), Stream: true,
				Call: func(context.Context, []byte) (io.ReadCloser, humane.Error) {
					return nil, humane.New("It is gone.", "Wait.")
				},
			})

			got, _ := io.ReadAll(answer)
			if strings.Contains(string(got), "response.completed") || answer.Searches() != 0 {
				t.Errorf("answer = %s", got)
			}
		})
	}
}

func BenchmarkResponses(b *testing.B) {
	var answer strings.Builder

	answer.WriteString(event("response.created", `"sequence_number":0,"response":{"id":"r"}`))

	for range 1000 {
		answer.WriteString(event("response.output_text.delta", `"sequence_number":1,"output_index":0,"item_id":"m","delta":"some words"`))
	}

	answer.WriteString(ended("completed", said))

	b.SetBytes(int64(answer.Len()))
	b.ReportAllocs()

	for b.Loop() {
		reader := intercept.New(searcher()).Run(b.Context(), intercept.Turn{Format: protocol.FormatResponses, First: io.NopCloser(strings.NewReader(answer.String())), Stream: true})
		_, _ = io.Copy(io.Discard, reader)
	}
}
