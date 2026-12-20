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

// unmarked takes the markers out again.
func unmarked(body string) string {
	return strings.ReplaceAll(body, cacheMarker, "")
}

// blocks writes the plain strings of the system prompt and of the user's
// turns as text blocks, which is all the markers change besides themselves.
func blocks(body string) string {
	for _, place := range []string{`"system":`, `{"role":"user","content":`} {
		parts := strings.Split(body, place+`"`)
		for index := 1; index < len(parts); index++ {
			end := 0
			for end < len(parts[index]) && parts[index][end] != '"' {
				if parts[index][end] == '\\' {
					end++
				}

				end++
			}

			parts[index] = `[{"type":"text","text":"` + parts[index][:end+1] + `}]` + parts[index][end+1:]
		}

		body = strings.Join(parts, place)
	}

	return body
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
		{
			name: "an earlier turn is a block as well, so that it stays one",
			body: `{"model":"m","messages":[{"role":"user","content":"a"},{"role":"user","content":""},{"role":"assistant","content":"b"},{"role":"user","content":"c"},{"role":"user","content":"d"}]}`,
			want: `{"model":"m","messages":[{"role":"user","content":[{"type":"text","text":"a"}]},{"role":"user","content":""},{"role":"assistant","content":"b"},` +
				`{"role":"user","content":[{"type":"text","text":"c",` + marker + `}]},{"role":"user","content":[{"type":"text","text":"d",` + marker + `}]}]}`,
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
// client sets them. Everything else stands still: without the markers, a
// request is the beginning of the next one, byte for byte.
func TestCachePointsFollowTheConversation(t *testing.T) {
	t.Parallel()

	head := `{"model":"m","max_tokens":10,"tools":[{"name":"read","input_schema":{"type":"object"}}],"system":"Be brief.","messages":[`
	turns := []string{`{"role":"user","content":"Question 0, with \"quotes\" and a } brace."}`}

	previous, before := "", ""

	for round := range 12 {
		body := head + strings.Join(turns, ",") + `]}`
		got := marked(t, body)

		if count := strings.Count(got, cacheMarker); count > 4 || count < 3 {
			t.Fatalf("round %d has %d markers", round, count)
		}

		if unmarked(got) != blocks(body) {
			t.Fatalf("round %d changed more than the markers and the strings:\n%s\n%s", round, blocks(body), unmarked(got))
		}

		if again := marked(t, body); again != got {
			t.Fatalf("round %d gives other bytes the second time", round)
		}

		if !strings.HasPrefix(unmarked(got), strings.TrimSuffix(previous, "]}")) {
			t.Fatalf("round %d changed what round %d sent:\n%s\n%s", round, round-1, previous, unmarked(got))
		}

		// The turn the last request wrote to the cache is in this one
		// byte for byte, marker included.
		if written := strings.LastIndex(before, cacheMarker); written >= 0 {
			turn := before[strings.LastIndex(before[:written], `{"role":"user"`) : written+len(cacheMarker)]
			if !strings.Contains(got, turn) {
				t.Fatalf("round %d doesn't read what round %d wrote to the cache:\n%s\n%s", round, round-1, turn, got)
			}
		}

		previous, before = unmarked(got), got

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
