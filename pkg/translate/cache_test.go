package translate_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/translate"
)

// marker is the field that holds a cache marker.
const marker = `"cache_control"`

// TestCacheMarkerLimit counts the cache markers of requests to Claude, which
// refuses a request with more than four. A client of another format can't
// set them, and the ones it sends anyway must not be added to the gateway's.
func TestCacheMarkerLimit(t *testing.T) {
	t.Parallel()

	const ownMarker = `,"cache_control":{"type":"ephemeral"}`

	cases := []struct {
		name   string
		client protocol.Format
		body   string
		cache  bool
		want   int
	}{
		{
			name: "one question", client: chat, cache: true, want: 1,
			body: `{"model":"m","messages":[{"role":"user","content":"Hi."}]}`,
		},
		{
			name: "a system prompt and tools", client: chat, cache: true, want: 3,
			body: `{"model":"m","tools":[{"type":"function","function":{"name":"f"}}],"messages":[{"role":"system","content":"Be brief."},{"role":"user","content":"Hi."}]}`,
		},
		{
			name: "many turns without a system prompt", client: chat, cache: true, want: 3,
			body: string(conversation(chat, 6)),
		},
		{
			name: "many turns with a system prompt", client: responses, cache: true, want: 4,
			body: string(conversation(responses, 6)),
		},
		{
			name: "five markers of the client", client: chat, cache: true, want: 4,
			body: `{"model":"m","tools":[{"type":"function","function":{"name":"f"}` + ownMarker + `}],"messages":[` +
				`{"role":"system","content":[{"type":"text","text":"Be brief."` + ownMarker + `}]},` +
				`{"role":"user","content":[{"type":"text","text":"One."` + ownMarker + `}]},{"role":"assistant","content":"Yes."},` +
				`{"role":"user","content":[{"type":"text","text":"Two."` + ownMarker + `}]},{"role":"assistant","content":"Yes."},` +
				`{"role":"user","content":[{"type":"text","text":"Three."` + ownMarker + `}]}]}`,
		},
		{
			name: "markers of the client without caching", client: chat, cache: false, want: 0,
			body: `{"model":"m","tools":[{"type":"function","function":{"name":"f"}` + ownMarker + `}],"messages":[` +
				`{"role":"user","content":[{"type":"text","text":"One."` + ownMarker + `}]}]}`,
		},
		{
			name: "many turns without caching", client: responses, cache: false, want: 0,
			body: string(conversation(responses, 6)),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			options := optionsFor(messages)
			options.Cache = tc.cache

			converted, problem := translate.NewRequest(translate.Direction{Client: tc.client, Upstream: messages}, []byte(tc.body), options)
			if problem != nil {
				t.Fatal(problem)
			}

			if got := strings.Count(string(converted.Body), marker); got != tc.want {
				t.Errorf("%d cache markers, want %d\n%s", got, tc.want, converted.Body)
			}
		})
	}
}

// TestCacheMarkersOfClients checks every place where a client can put a
// cache marker. The OpenAI formats cache on their own, so the marker is left
// out, and the report has to say so. A marker that vanishes without a trace
// leaves nobody able to explain a bill without cache reads.
func TestCacheMarkersOfClients(t *testing.T) {
	t.Parallel()

	const (
		ownMarker = `,"cache_control":{"type":"ephemeral"}`
		question  = `"messages":[{"role":"user","content":"Hi."}]`
		block     = "messages[].content[].cache_control"
	)

	inTurn := func(blocks string) string {
		return `"messages":[{"role":"user","content":[` + blocks + `]}]`
	}

	cases := []struct {
		name   string
		client protocol.Format
		fields string
		want   string
	}{
		{name: "the whole request", client: messages, fields: `"cache_control":{"type":"ephemeral"},` + question, want: "cache_control"},
		{name: "the system prompt", client: messages, fields: `"system":[{"type":"text","text":"Be brief."` + ownMarker + `}],` + question, want: "system[].cache_control"},
		{name: "a tool", client: messages, fields: `"tools":[{"name":"f","input_schema":{"type":"object"}` + ownMarker + `}],` + question, want: "tools[].cache_control"},
		{name: "text", client: messages, fields: inTurn(`{"type":"text","text":"Hi."` + ownMarker + `}`), want: block},
		{name: "an image", client: messages, fields: inTurn(`{"type":"image","source":{"type":"base64","media_type":"image/png","data":"AAAA"}` + ownMarker + `}`), want: block},
		{name: "a document", client: messages, fields: inTurn(`{"type":"document","source":{"type":"text","media_type":"text/plain","data":"x"}` + ownMarker + `}`), want: block},
		{name: "a search result", client: messages, fields: inTurn(`{"type":"search_result","title":"T","source":"S","content":[{"type":"text","text":"x"}]` + ownMarker + `}`), want: block},
		{
			name: "a tool call", client: messages, want: block,
			fields: `"messages":[{"role":"user","content":"Hi."},{"role":"assistant","content":[{"type":"tool_use","id":"toolu_1","name":"f","input":{}` + ownMarker + `}]},` +
				`{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"1"}]}]`,
		},
		{
			name: "a tool result", client: messages, want: block,
			fields: `"messages":[{"role":"user","content":"Hi."},{"role":"assistant","content":[{"type":"tool_use","id":"toolu_1","name":"f","input":{}}]},` +
				`{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"1"` + ownMarker + `}]}]`,
		},
		{
			name: "a tool reference in a result", client: messages, want: "messages[].content[].content[].cache_control",
			fields: `"messages":[{"role":"user","content":"Hi."},{"role":"assistant","content":[{"type":"tool_use","id":"toolu_1","name":"f","input":{}}]},` +
				`{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":[{"type":"tool_reference","tool_name":"g"` + ownMarker + `}]}]}]`,
		},
		{name: "a tool of a Chat client", client: chat, fields: `"tools":[{"type":"function","function":{"name":"f"}` + ownMarker + `}],` + question, want: "tools[].cache_control"},
		{name: "text of a Chat client", client: chat, fields: inTurn(`{"type":"text","text":"Hi."` + ownMarker + `}`), want: block},
	}

	for _, tc := range cases {
		for _, upstream := range []protocol.Format{responses, chat} {
			if upstream == tc.client {
				continue
			}

			t.Run(tc.name+" to "+string(upstream), func(t *testing.T) {
				t.Parallel()

				converted := convert(t, tc.client, upstream, []byte(`{"model":"m","max_tokens":10,`+tc.fields+`}`))

				if strings.Contains(string(converted.Body), marker) {
					t.Errorf("the marker reached the provider\n%s", converted.Body)
				}

				if !slices.Contains(converted.Dropped, tc.want) {
					t.Errorf("dropped %q, want %q", converted.Dropped, tc.want)
				}
			})
		}
	}
}
