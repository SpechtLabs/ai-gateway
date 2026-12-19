package intercept_test

import (
	"bytes"
	"reflect"
	"strings"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/websearch/intercept"
)

func TestTool(t *testing.T) {
	t.Parallel()

	const (
		before = "{ \"model\": \"m\",\n \"tool_choice\": {\"type\":\"tool\",\"name\":\"web_search\"}, \"tools\": [ {\"name\":\"a\"} , "
		after  = " , {\"name\":\"b\"} ],\n \"messages\": [ {\"role\":\"user\", \"content\":\"web_search <\\u0041>\"} ] }"
	)

	cases := []struct {
		name, tool string
		want       intercept.Settings
		says       []string
		problem    string
	}{
		{name: "bare", tool: `{"type":"web_search_20250305","name":"web_search"}`},
		{
			name: "everything",
			tool: `{"type":"web_search_20250305","name":"web_search","max_uses":3,"blocked_domains":["example.com/a/*"],"cache_control":{"type":"ephemeral"},` +
				`"user_location":{"type":"approximate","city":"Berlin","country":"DE","timezone":"Europe/Berlin"}}`,
			want: intercept.Settings{MaxUses: 3, BlockedDomains: []string{"example.com/a/*"}, UserLocation: intercept.Location{City: "Berlin", Country: "DE", Timezone: "Europe/Berlin"}},
			says: []string{"Berlin, DE", "Europe/Berlin"},
		},
		{
			name: "allowed", tool: `{"type":"web_search_20250305","name":"web_search","max_uses":null,"allowed_domains":["example.com"]}`,
			want: intercept.Settings{AllowedDomains: []string{"example.com"}}, says: []string{"pages of: example.com."},
		},
		{name: "both lists", tool: `{"type":"web_search_20250305","allowed_domains":["a.com"],"blocked_domains":["b.com"]}`, problem: "both"},
		{name: "scheme", tool: `{"type":"web_search_20250305","allowed_domains":["https://secret.example"]}`, problem: "domain"},
		{name: "wildcard", tool: `{"type":"web_search_20250305","allowed_domains":["*.example.com"]}`, problem: "domain"},
		{name: "no uses", tool: `{"type":"web_search_20250305","max_uses":0}`, problem: "max_uses"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got, settings, problem := intercept.Request([]byte(before + tc.tool + after))
			if tc.problem != "" {
				if problem == nil || !strings.Contains(problem.Error(), tc.problem) || strings.Contains(problem.Error(), "secret") {
					t.Errorf("problem = %v, want one about %q", problem, tc.problem)
				}

				return
			}

			if problem != nil {
				t.Fatal(problem.Display())
			}

			if !reflect.DeepEqual(settings, tc.want) {
				t.Errorf("settings = %+v, want %+v", settings, tc.want)
			}

			middle, hasBefore := bytes.CutPrefix(got, []byte(before))
			middle, hasAfter := bytes.CutSuffix(middle, []byte(after))

			if !hasBefore || !hasAfter {
				t.Fatalf("other bytes changed: %s", got)
			}

			tool := gjson.ParseBytes(middle)
			if tool.Get("type").Exists() || tool.Get("name").String() != "web_search" || tool.Get("input_schema.properties.query.type").String() != "string" {
				t.Errorf("tool = %s", middle)
			}

			if want := gjson.Get(tc.tool, "cache_control").Raw; tool.Get("cache_control").Raw != want {
				t.Errorf("cache_control = %s, want %s", tool.Get("cache_control").Raw, want)
			}

			for _, part := range tc.says {
				if !strings.Contains(tool.Get("description").String(), part) {
					t.Errorf("the description doesn't say %q", part)
				}
			}
		})
	}
}

func TestHistory(t *testing.T) {
	t.Parallel()

	const (
		call     = `{"type":"server_tool_use","id":"srvtoolu_01A","name":"web_search","input":{"query":"go"}}`
		wantCall = `{"type":"tool_use","id":"toolu_01A","name":"web_search","input":{"query":"go"}}`
		failed   = `{"type":"tool_result","tool_use_id":"toolu_01A","content":[{"type":"text","text":"The search did not work. The web search is not available at the moment."}],"is_error":true}`
	)

	cases := []struct{ name, messages, want string }{
		{
			name:     "untouched without a search",
			messages: `[ {"role":"user","content":"web_search"}, {"content":[ {"text":"a","type":"text","citations":null} ],"role":"assistant"} ]`,
		},
		{
			name: "of Anthropic, with citations and a cache breakpoint",
			messages: `[{"role":"user","content":"Hi"},{"role":"assistant","content":[` + call +
				`,{"type":"web_search_tool_result","tool_use_id":"srvtoolu_01A","cache_control":{"type":"ephemeral"},"content":[{"type":"web_search_result","url":"https://example.com","title":"T","encrypted_content":"EqgfCio","page_age":"April 30, 2025"}]}` +
				`,{"type":"text","text":" "},{"citations":[{"type":"web_search_result_location","url":"https://example.com","title":"T","encrypted_index":"Eo8B","cited_text":"c"}],"type":"text","text":"So."}]},{"role":"user","content":"Ok"}]`,
			want: `[{"role":"user","content":"Hi"},{"role":"assistant","content":[` + wantCall + `]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_01A","content":[{"type":"text","text":` +
				`"Title: T\nAddress: https://example.com\nDate: April 30, 2025\n\nThe text of this page is no longer available."}],"cache_control":{"type":"ephemeral"}}]},` +
				`{"role":"assistant","content":[{"type":"text","text":"So."}]},{"role":"user","content":"Ok"}]`,
		},
		{
			name:     "nothing found, and the answer ends there",
			messages: `[{"role":"assistant","content":[` + call + `,{"type":"web_search_tool_result","tool_use_id":"srvtoolu_01A","content":[]}]},{"content": "Ok" , "role":"user"}]`,
			want: `[{"role":"assistant","content":[` + wantCall + `]},{"content": [{"type":"tool_result","tool_use_id":"toolu_01A","content":[{"type":"text","text":"The search found no pages."}]},` +
				`{"type":"text","text":"Ok"}] , "role":"user"}]`,
		},
		{
			name:     "cut off at the end of the conversation",
			messages: `[{"role":"assistant","content":[` + call + `]}]`,
			want:     `[{"role":"assistant","content":[` + wantCall + `]},{"role":"user","content":[` + failed + `]}]`,
		},
		{
			name: "put off by Anthropic",
			messages: `[{"role":"assistant","content":[` + call + `,{"type":"tool_use","id":"toolu_01C","name":"x","input":{}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_01C"}]},` +
				`{"role":"assistant","content":[{"type":"web_search_tool_result","tool_use_id":"srvtoolu_01A","content":{"type":"web_search_tool_result_error","error_code":"unavailable"}},{"type":"text","text":"No."}]}]`,
			want: `[{"role":"assistant","content":[` + wantCall + `,{"type":"tool_use","id":"toolu_01C","input":{},"name":"x"}]},{"role":"user","content":[` + failed + `,{"type":"tool_result","tool_use_id":"toolu_01C"}]},` +
				`{"role":"assistant","content":[{"type":"text","text":"No."}]}]`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if tc.want == "" {
				tc.want = tc.messages
			}

			got, _, problem := intercept.Request([]byte(`{"messages":` + tc.messages + `, "x":1}`))
			if problem != nil {
				t.Fatal(problem.Display())
			}

			if want := `{"messages":` + tc.want + `, "x":1}`; string(got) != want {
				t.Errorf("got  %s\nwant %s", got, want)
			}
		})
	}
}

func BenchmarkRequest(b *testing.B) {
	const turn = `{"role":"user","content":"Question"},{"role":"assistant","content":[{"type":"server_tool_use","id":"srvtoolu_01A","name":"web_search","input":{"query":"go"}},` +
		`{"type":"web_search_tool_result","tool_use_id":"srvtoolu_01A","content":[{"type":"web_search_result","url":"u","title":"t","encrypted_content":"aigw.search.v1:`

	one := turn + strings.Repeat("Some text. ", 400) + `"}]},{"type":"text","text":"Answer"}]},`
	body := []byte(`{"tools":[{"type":"web_search_20250305","name":"web_search"}],"messages":[` + strings.Repeat(one, 100) + `{"role":"user","content":"End"}]}`)

	b.SetBytes(int64(len(body)))
	b.ReportAllocs()

	for b.Loop() {
		if _, _, problem := intercept.Request(body); problem != nil {
			b.Fatal(problem)
		}
	}
}
