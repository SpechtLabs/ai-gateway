package execute

import (
	"strings"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/protocol/scan"
)

// marked returns the request with cache markers, as it goes out.
func marked(t testing.TB, body string) string {
	t.Helper()

	object, parseErr := scan.Parse([]byte(body))
	if parseErr != nil {
		t.Fatal(parseErr.Display())
	}

	return string(object.Edit(cachePoints(object)...))
}

// unmarked takes the markers out again, and turns the text blocks that
// stood for a plain string back into it.
func unmarked(body string) string {
	body = strings.ReplaceAll(body, cacheMarker+`}]`, "\x00")
	body = strings.ReplaceAll(body, cacheMarker, "")

	for {
		end := strings.IndexByte(body, 0)
		if end < 0 {
			return body
		}

		const opened = `[{"type":"text","text":`
		if start := strings.LastIndex(body[:end], opened); start >= 0 && !strings.Contains(body[start+len(opened):end], `{"type"`) {
			body = body[:start] + body[start+len(opened):end] + body[end+1:]

			continue
		}

		body = body[:end] + "}]" + body[end+1:]
	}
}

func TestCachePoints(t *testing.T) {
	t.Parallel()

	const (
		marker = `"cache_control":{"type":"ephemeral"}`
		tools  = `"tools":[{"name":"read","input_schema":{"type":"object"}},{"name":"write","input_schema":{"type":"object"}}]`
	)

	cases := []struct {
		name string
		body string
		want string
	}{
		{
			name: "tools, a system prompt in blocks and three turns",
			body: `{"model":"m",` + tools + `,"system":[{"type":"text","text":"Be brief."},{"type":"text","text":"Be kind."}],"messages":[` +
				`{"role":"user","content":[{"type":"text","text":"one"}]},{"role":"assistant","content":[{"type":"text","text":"two"}]},` +
				`{"role":"user","content":[{"type":"text","text":"three"}]},{"role":"assistant","content":[{"type":"tool_use","id":"t","name":"read","input":{}}]},` +
				`{"role":"user","content":[{"type":"tool_result","tool_use_id":"t","content":"four"},{"type":"text","text":"five"}]}],"max_tokens":10}`,
			want: `{"model":"m","tools":[{"name":"read","input_schema":{"type":"object"}},{"name":"write","input_schema":{"type":"object"},` + marker + `}]` +
				`,"system":[{"type":"text","text":"Be brief."},{"type":"text","text":"Be kind.",` + marker + `}],"messages":[` +
				`{"role":"user","content":[{"type":"text","text":"one"}]},{"role":"assistant","content":[{"type":"text","text":"two"}]},` +
				`{"role":"user","content":[{"type":"text","text":"three",` + marker + `}]},{"role":"assistant","content":[{"type":"tool_use","id":"t","name":"read","input":{}}]},` +
				`{"role":"user","content":[{"type":"tool_result","tool_use_id":"t","content":"four"},{"type":"text","text":"five",` + marker + `}]}],"max_tokens":10}`,
		},
		{
			name: "plain strings become the block they stand for",
			body: `{"model":"m","system":"Be \"brief\".","messages":[{"role":"user","content":"Hi } there ]"}]}`,
			want: `{"model":"m","system":[{"type":"text","text":"Be \"brief\".",` + marker + `}],"messages":[{"role":"user","content":[{"type":"text","text":"Hi } there ]",` + marker + `}]}]}`,
		},
		{
			name: "spacing stays",
			body: "{ \"model\": \"m\",\n  \"messages\": [\n    { \"role\": \"user\", \"content\": [ { \"type\": \"text\", \"text\": \"Hi\" } ] }\n  ]\n}",
			want: "{ \"model\": \"m\",\n  \"messages\": [\n    { \"role\": \"user\", \"content\": [ { \"type\": \"text\", \"text\": \"Hi\"," + marker + "} ] }\n  ]\n}",
		},
		{
			name: "a client that sets its own is left alone",
			body: `{"model":"m","system":[{"type":"text","text":"Be brief.","cache_control":{"type":"ephemeral","ttl":"1h"}}],"messages":[{"role":"user","content":"Hi"}]}`,
			want: `{"model":"m","system":[{"type":"text","text":"Be brief.","cache_control":{"type":"ephemeral","ttl":"1h"}}],"messages":[{"role":"user","content":"Hi"}]}`,
		},
		{
			name: "a client that asks for automatic caching is left alone",
			body: `{"model":"m","cache_control":{"type":"ephemeral"},"messages":[{"role":"user","content":"Hi"}]}`,
			want: `{"model":"m","cache_control":{"type":"ephemeral"},"messages":[{"role":"user","content":"Hi"}]}`,
		},
		{
			name: "nothing to mark",
			body: `{"model":"m","tools":[],"system":"","messages":[{"role":"user","content":""},{"role":"user","content":[]},{"role":"assistant","content":"Hi"}]}`,
			want: `{"model":"m","tools":[],"system":"","messages":[{"role":"user","content":""},{"role":"user","content":[]},{"role":"assistant","content":"Hi"}]}`,
		},
		{
			name: "only the user's turns count",
			body: `{"model":"m","messages":[{"role":"user","content":"a"},{"role":"assistant","content":"b"},{"role":"assistant","content":"c"}]}`,
			want: `{"model":"m","messages":[{"role":"user","content":[{"type":"text","text":"a",` + marker + `}]},{"role":"assistant","content":"b"},{"role":"assistant","content":"c"}]}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got := marked(t, tc.body)
			if got != tc.want {
				t.Errorf("got  %s\nwant %s", got, tc.want)
			}

			if !gjson.Valid(got) {
				t.Errorf("not JSON: %s", got)
			}

			if again := marked(t, tc.body); again != got {
				t.Errorf("the same request gave other bytes:\n%s\n%s", got, again)
			}
		})
	}
}

// A conversation grows by a turn of each side per request. Every request
// has to read what the one before wrote: the turn that was the last one
// then carries a marker again, with the same bytes, and nothing but the
// markers differs from what the client sent. More than four markers would
// make Claude refuse the request.
//
// The markers of the turns move on with the conversation, as they do when a
// client sets them, and a turn that is a plain string is a text block only
// while it carries one. The provider's cache goes by the content of the
// prompt, which both forms share.
func TestCachePointsFollowTheConversation(t *testing.T) {
	t.Parallel()

	head := `{"model":"m","max_tokens":10,"tools":[{"name":"read","input_schema":{"type":"object"}}],"system":"Be brief.","messages":[`
	turns := []string{`{"role":"user","content":"Question 0, with \"quotes\" and a } brace."}`}

	previous := ""

	for round := range 12 {
		body := head + strings.Join(turns, ",") + `]}`
		got := marked(t, body)

		if count := strings.Count(got, cacheMarker); count > 4 || count < 3 {
			t.Fatalf("round %d has %d markers", round, count)
		}

		if unmarked(got) != body {
			t.Fatalf("round %d changed more than the markers:\n%s\n%s", round, body, unmarked(got))
		}

		// The turn the last request wrote to the cache is in this one
		// byte for byte, marker included.
		if written := strings.LastIndex(previous, cacheMarker); written >= 0 {
			turn := previous[strings.LastIndex(previous[:written], `{"role":"user"`) : written+len(cacheMarker)]
			if !strings.Contains(got, turn) {
				t.Fatalf("round %d doesn't read what round %d wrote to the cache:\n%s\n%s", round, round-1, turn, got)
			}
		}

		previous = got

		// One round in three answers with a tool call, whose result is
		// the next turn of the user.
		if round%3 == 1 {
			turns = append(turns, `{"role":"assistant","content":[{"type":"tool_use","id":"t`+string(rune('a'+round))+`","name":"read","input":{}}]}`,
				`{"role":"user","content":[{"type":"tool_result","tool_use_id":"t`+string(rune('a'+round))+`","content":"A file."}]}`)

			continue
		}

		turns = append(turns, `{"role":"assistant","content":[{"type":"text","text":"Answer."}]}`, `{"role":"user","content":"Question."}`)
	}
}

// BenchmarkCachePoints measures the markers for a conversation of 400 kB,
// which is what the option adds to such a request.
func BenchmarkCachePoints(b *testing.B) {
	turn := `{"role":"user","content":[{"type":"text","text":"` + strings.Repeat("some code and \\\"text\\\" ", 180) + `"}]},`
	body := []byte(`{"model":"m","stream":true,"max_tokens":64000,"system":"Be brief.","messages":[` + strings.TrimSuffix(strings.Repeat(turn, 100), ",") + `]}`)

	object, parseErr := scan.Parse(body)
	if parseErr != nil {
		b.Fatal(parseErr.Display())
	}

	b.SetBytes(int64(len(body)))
	b.ReportAllocs()

	for b.Loop() {
		if changes := cachePoints(object); len(changes) != 2 {
			b.Fatalf("%d changes", len(changes))
		}
	}
}
