package intercept_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/protocol/anthropic"
	"github.com/spechtlabs/ai-gateway/pkg/protocol/sse"
	"github.com/spechtlabs/ai-gateway/pkg/websearch"
	"github.com/spechtlabs/ai-gateway/pkg/websearch/intercept"
	"github.com/spechtlabs/ai-gateway/pkg/websearch/mocks"
)

var update = flag.Bool("update", false, "write the golden files")

// request is what the client sends first.
const request = `{"model":"claude-opus-5-5","max_tokens":1024,"stream":true,` +
	`"tools":[{"type":"web_search_20250305","name":"web_search","max_uses":5},{"name":"read_file","input_schema":{"type":"object"}}],` +
	`"messages":[{"role":"user","content":"What is the newest Go release?"}]}`

// upstream answers the calls of one turn one after the other.
type upstream struct {
	answers [][]byte
	chunk   int
	bodies  [][]byte
}

func (upstream *upstream) answer() io.ReadCloser {
	var reader io.Reader = bytes.NewReader(upstream.answers[0])
	if upstream.chunk > 0 {
		reader = &chunks{content: upstream.answers[0], size: upstream.chunk}
	}

	upstream.answers = upstream.answers[1:]

	return io.NopCloser(reader)
}

func (upstream *upstream) call(_ context.Context, body []byte) (io.ReadCloser, humane.Error) {
	upstream.bodies = append(upstream.bodies, bytes.Clone(body))
	if len(upstream.answers) == 0 {
		return nil, humane.New("There is no answer left.", "Fix the test.")
	}

	return upstream.answer(), nil
}

// chunks returns a fixed number of bytes per read.
type chunks struct {
	content []byte
	size    int
}

func (chunks *chunks) Read(buffer []byte) (int, error) {
	if len(chunks.content) == 0 {
		return 0, io.EOF
	}

	count := copy(buffer, chunks.content[:min(chunks.size, len(chunks.content))])
	chunks.content = chunks.content[count:]

	return count, nil
}

func searcher() *mocks.Searcher {
	return &mocks.Searcher{SearchFunc: func(_ context.Context, query websearch.Query) ([]websearch.Result, humane.Error) {
		if query.Text == "failing" {
			return nil, humane.New("The service is down.", "Wait.")
		}

		return []websearch.Result{
			{URL: "https://example.com/go", Title: "Releases <all> & more", Text: "Found for “" + query.Text + "”:\n\t\"1.27\" \u2028 \\o/ \xff", Published: "2026-08-11"},
			{URL: "https://example.org/", Text: "Second page."},
		}, nil
	}}
}

func recorded(t *testing.T, name string) [][]byte {
	t.Helper()

	paths, globErr := filepath.Glob(filepath.Join("testdata", name, "upstream-*.sse"))
	if globErr != nil || len(paths) == 0 {
		t.Fatalf("no recording %q: %v", name, globErr)
	}

	answers := make([][]byte, 0, len(paths))

	for _, path := range paths {
		content, readErr := os.ReadFile(path)
		if readErr != nil {
			t.Fatal(readErr)
		}

		answers = append(answers, content)
	}

	return answers
}

func golden(t *testing.T, path string, got []byte) {
	t.Helper()

	if *update {
		if writeErr := os.WriteFile(path, got, 0o600); writeErr != nil {
			t.Fatal(writeErr)
		}
	}

	want, readErr := os.ReadFile(path)
	if readErr != nil {
		t.Fatal(readErr)
	}

	if !bytes.Equal(got, want) {
		t.Errorf("%s differs, got:\n%s", path, got)
	}
}

// result is what a turn left behind.
type result struct {
	content  []byte
	bodies   [][]byte
	searches int
	failures int
}

func play(t *testing.T, body string, upstream *upstream, stream bool, maxUses int) result {
	t.Helper()

	converted, settings, requestErr := intercept.Request([]byte(body))
	if requestErr != nil {
		t.Fatal(requestErr.Display())
	}

	answer := intercept.New(searcher()).Run(t.Context(), intercept.Turn{Body: converted, First: upstream.answer(), Stream: stream, Settings: settings, MaxUses: maxUses, Call: upstream.call})
	defer func() { _ = answer.Close() }()

	content, readErr := io.ReadAll(answer)
	if readErr != nil {
		t.Fatal(readErr)
	}

	return result{content: content, bodies: upstream.bodies, searches: answer.Searches(), failures: len(answer.Failures())}
}

func TestStream(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name               string
		maxUses            int
		searches, failures int
	}{
		{name: "plain"},
		{name: "single", searches: 1},
		{name: "parallel", searches: 2},
		{name: "rounds", searches: 3},
		{name: "mixed", searches: 1},
		{name: "cut-off"},
		{name: "max-uses", maxUses: 1, searches: 1},
		{name: "unavailable", failures: 1},
		{name: "broken", searches: 1},
		{name: "error-event", searches: 1},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			answers := recorded(t, tc.name)
			got := play(t, request, &upstream{answers: answers}, true, tc.maxUses)

			golden(t, filepath.Join("testdata", tc.name, "client.sse"), got.content)

			if len(got.bodies) > 0 {
				golden(t, filepath.Join("testdata", tc.name, "calls.jsonl"), append(bytes.Join(got.bodies, []byte("\n")), '\n'))
			}

			if got.searches != tc.searches || got.failures != tc.failures {
				t.Errorf("searches %d and failures %d, want %d and %d", got.searches, got.failures, tc.searches, tc.failures)
			}

			if tc.name == "plain" && !bytes.Equal(got.content, answers[0]) {
				t.Error("an answer without a search was changed")
			}

			for size := 1; size <= 700; size++ {
				cut := play(t, request, &upstream{answers: answers, chunk: size}, true, tc.maxUses)
				if !bytes.Equal(cut.content, got.content) {
					t.Fatalf("pieces of %d bytes give another answer", size)
				}
			}
		})
	}
}

// client puts a message together from events the way the SDKs do. Encoding
// a map sorts the fields and escapes other characters than we do, so the
// bytes differ from everything the gateway writes.
func client(t *testing.T, stream []byte) map[string]any {
	t.Helper()

	var (
		message map[string]any
		blocks  []any
		partial string
		stops   int
	)

	tap := sse.NewTap(func(data []byte) {
		var event map[string]any
		if decodeErr := json.Unmarshal(data, &event); decodeErr != nil {
			t.Fatal(decodeErr)
		}

		index := -1
		if number, isNumber := event["index"].(float64); isNumber {
			index = int(number)
		}

		switch event["type"] {
		case "message_start":
			if message != nil {
				t.Fatal("two message_start")
			}

			message = event["message"].(map[string]any)
		case "content_block_start":
			if index != len(blocks) || stops != len(blocks) {
				t.Fatalf("block %d starts after %d blocks, %d of them complete", index, len(blocks), stops)
			}

			blocks, partial = append(blocks, event["content_block"]), ""
		case "content_block_delta":
			block, delta := blocks[index].(map[string]any), event["delta"].(map[string]any)

			switch delta["type"] {
			case "text_delta":
				block["text"] = block["text"].(string) + delta["text"].(string)
			case "thinking_delta":
				block["thinking"] = block["thinking"].(string) + delta["thinking"].(string)
			case "signature_delta":
				block["signature"] = delta["signature"]
			case "input_json_delta":
				partial += delta["partial_json"].(string)
			}
		case "content_block_stop":
			stops++

			if partial != "" {
				var input any
				if decodeErr := json.Unmarshal([]byte(partial), &input); decodeErr != nil {
					t.Fatal(decodeErr)
				}

				blocks[index].(map[string]any)["input"] = input
			}
		case "message_delta":
			message["stop_reason"] = event["delta"].(map[string]any)["stop_reason"]
			message["usage"] = event["usage"]
		}
	})
	tap.Feed(stream)

	message["content"] = blocks

	return message
}

// continued returns the client's next request.
func continued(t *testing.T, body string, messages ...any) string {
	t.Helper()

	var request map[string]any
	if decodeErr := json.Unmarshal([]byte(body), &request); decodeErr != nil {
		t.Fatal(decodeErr)
	}

	request["messages"] = append(request["messages"].([]any), messages...)

	encoded, encodeErr := json.Marshal(request)
	if encodeErr != nil {
		t.Fatal(encodeErr)
	}

	return string(encoded)
}

func raws(body []byte) []string {
	messages := gjson.GetBytes(body, "messages").Array()
	found := make([]string, 0, len(messages))

	for _, message := range messages {
		found = append(found, message.Raw)
	}

	return found
}

// TestSameBytes is the promise that signed reasoning depends on: what the
// model saw during a turn is what it sees in every later one.
func TestSameBytes(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"single", "parallel", "rounds", "max-uses", "unavailable"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			request := continued(t, request)
			first := play(t, request, &upstream{answers: recorded(t, name)}, true, 2)
			saw := first.bodies[len(first.bodies)-1]

			assistant := map[string]any{"role": "assistant", "content": client(t, first.content)["content"]}
			second := continued(t, request, assistant, map[string]any{"role": "user", "content": "Thanks. And Rust?"})

			converted, _, requestErr := intercept.Request([]byte(second))
			if requestErr != nil {
				t.Fatal(requestErr.Display())
			}

			want, got := raws(saw), raws(converted)
			if len(got) != len(want)+2 {
				t.Fatalf("%d messages, want %d:\n%s", len(got), len(want)+2, converted)
			}

			for index := range want {
				if got[index] != want[index] {
					t.Errorf("message %d was\n%s\nand became\n%s", index, want[index], got[index])
				}
			}

			if gjson.GetBytes(converted, "tools").Raw != gjson.GetBytes(saw, "tools").Raw {
				t.Error("the tool changed")
			}

			// Another search in the second turn, and a third turn.
			next := play(t, second, &upstream{answers: recorded(t, "rounds")}, true, 0)
			third := continued(t, second, map[string]any{"role": "assistant", "content": client(t, next.content)["content"]},
				map[string]any{"role": "user", "content": "Bye."})

			last, _, lastErr := intercept.Request([]byte(third))
			if lastErr != nil {
				t.Fatal(lastErr.Display())
			}

			before, after := raws(next.bodies[len(next.bodies)-1]), raws(last)
			if len(after) != len(before)+2 || strings.Join(after[:len(before)], "\n") != strings.Join(before, "\n") {
				t.Errorf("the second turn was\n%s\nand became\n%s", strings.Join(before, "\n"), strings.Join(after, "\n"))
			}
		})
	}
}

func TestMixedTurnGoesOn(t *testing.T) {
	t.Parallel()

	first := play(t, request, &upstream{answers: recorded(t, "mixed")}, true, 0)
	if len(first.bodies) != 0 || client(t, first.content)["stop_reason"] != "tool_use" {
		t.Fatalf("the client has to run its tool first, got %d calls", len(first.bodies))
	}

	second := continued(t, request, map[string]any{"role": "assistant", "content": client(t, first.content)["content"]},
		map[string]any{"role": "user", "content": []any{map[string]any{"type": "tool_result", "tool_use_id": "toolu_bdrk_01Bbbb", "content": "go 1.27"}}})

	converted, settings, requestErr := intercept.Request([]byte(second))
	if requestErr != nil {
		t.Fatal(requestErr.Display())
	}

	if settings.Used != 1 || settings.MaxUses != 5 {
		t.Errorf("settings = %+v, want 1 of 5 searches used", settings)
	}

	messages := gjson.GetBytes(converted, "messages").Array()
	if len(messages) != 3 {
		t.Fatalf("messages = %s", converted)
	}

	order := fmt.Sprint(messages[1].Get("content.#.type"), messages[1].Get("content.#.id"), messages[2].Get("content.#.tool_use_id"))
	if order != `["text","tool_use","tool_use"] ["toolu_bdrk_01Aaaa","toolu_bdrk_01Bbbb"] ["toolu_bdrk_01Aaaa","toolu_bdrk_01Bbbb"]` {
		t.Errorf("order = %s", order)
	}
}

// TestMeter checks the sum with the code that bills it.
func TestMeter(t *testing.T) {
	t.Parallel()

	got := play(t, request, &upstream{answers: recorded(t, "single")}, true, 0)
	meter := (anthropic.Codec{}).NewMeter()
	meter.Feed(got.content)

	usage, complete := meter.Usage()
	if !complete || usage.Input != 1300 || usage.CacheRead != 600 || usage.CacheWrite != 60 || usage.Output != 90 || usage.WebSearches != 1 {
		t.Errorf("usage = %+v, complete %v", usage, complete)
	}
}

func TestWhole(t *testing.T) {
	t.Parallel()

	const (
		plain = `{ "id":"msg_1","type":"message","content":[{"type":"text","text":"Hi"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":2}}`
		one   = `{"id":"msg_1","type":"message","role":"assistant","content":[{"type":"thinking","thinking":"Hm.","signature":"c2ln"},{"type":"tool_use","id":"call-1","name":"web_search","input":{"query":"go"}}],"stop_reason":"tool_use","stop_sequence":null,"usage":{"input_tokens":10,"output_tokens":5,"service_tier":"standard"}}`
		two   = `{"id":"msg_2","type":"message","role":"assistant","content":[{"type":"text","text":"1.27"}],"stop_reason":"end_turn","stop_sequence":null,"usage":{"input_tokens":30,"output_tokens":7,"service_tier":"standard"}}`
	)

	if got := play(t, request, &upstream{answers: [][]byte{[]byte(plain)}}, false, 0); string(got.content) != plain {
		t.Errorf("an answer without a search became %s", got.content)
	}

	first := continued(t, request)
	got := play(t, first, &upstream{answers: [][]byte{[]byte(one), []byte(two)}}, false, 0)
	message := gjson.ParseBytes(got.content)

	for path, want := range map[string]string{
		"id": "msg_1", "stop_reason": "end_turn", "content.#.type": `["thinking","server_tool_use","web_search_tool_result","text"]`,
		"content.1.id": "srvtoolu_0aigw63616c6c2d31", "content.2.tool_use_id": "srvtoolu_0aigw63616c6c2d31", "content.2.content.#": "2",
		"usage": `{"input_tokens":40,"output_tokens":12,"service_tier":"standard","server_tool_use":{"web_search_requests":1}}`,
	} {
		if message.Get(path).String() != want {
			t.Errorf("%s = %s, want %s", path, message.Get(path), want)
		}
	}

	next := continued(t, first, map[string]any{"role": "assistant", "content": json.RawMessage(message.Get("content").Raw)}, map[string]any{"role": "user", "content": "Ok"})

	converted, _, requestErr := intercept.Request([]byte(next))
	if requestErr != nil {
		t.Fatal(requestErr.Display())
	}

	if want := raws(got.bodies[0]); strings.Join(raws(converted)[:len(want)], "\n") != strings.Join(want, "\n") {
		t.Errorf("the conversation changed to %s", converted)
	}
}

// TestLimits has a model that never stops searching.
func TestLimits(t *testing.T) {
	t.Parallel()

	search := []byte(`{"id":"m","content":[{"type":"tool_use","id":"toolu_1","name":"web_search","input":{"query":"go"}}],"stop_reason":"tool_use","usage":{"output_tokens":1}}`)
	many := &upstream{}

	for range 40 {
		many.answers = append(many.answers, search)
	}

	body := strings.Replace(request, `"messages"`, `"tool_choice":{"type":"tool","name":"web_search","disable_parallel_tool_use":true},"messages"`, 1)

	got := play(t, body, many, false, 3)
	if got.searches != 3 || len(got.bodies) != 5 {
		t.Errorf("%d searches and %d calls, want 3 and 5", got.searches, len(got.bodies))
	}

	if stop := gjson.GetBytes(got.content, "stop_reason").String(); stop != "end_turn" {
		t.Errorf("stop_reason = %q, but the client has nothing to do", stop)
	}

	for index, want := range map[int]string{0: `{"type":"auto","disable_parallel_tool_use":true}`, 4: `{"type":"none"}`} {
		if choice := gjson.GetBytes(got.bodies[index], "tool_choice").Raw; choice != want {
			t.Errorf("tool_choice of call %d = %s, want %s", index, choice, want)
		}
	}
}

func TestQueries(t *testing.T) {
	t.Parallel()

	long := strings.Repeat("wörter ", 50)
	mock := searcher()
	answer := intercept.New(mock, intercept.WithMaxResults(1)).Run(t.Context(), intercept.Turn{
		Body: []byte(request), Settings: intercept.Settings{AllowedDomains: []string{"example.org"}},
		First: io.NopCloser(strings.NewReader(`{"id":"m","content":[{"type":"tool_use","id":"toolu_1","name":"web_search","input":{"query":"` + long + `"}},{"type":"tool_use","id":"toolu_2","name":"x","input":{}}],"stop_reason":"tool_use"}`)),
	})

	content, readErr := io.ReadAll(answer)
	if readErr != nil {
		t.Fatal(readErr)
	}

	if want := strings.TrimSpace(strings.Repeat("wörter ", 28)); mock.Queries()[0] != (websearch.Query{Text: want, MaxResults: 25}) {
		t.Errorf("query = %+v", mock.Queries()[0])
	}

	if urls := gjson.GetBytes(content, "content.#(type==web_search_tool_result).content.#.url").String(); urls != `["https://example.org/"]` {
		t.Errorf("results = %s", urls)
	}
}

func TestProblems(t *testing.T) {
	t.Parallel()

	search := recorded(t, "single")[0]
	broken := errors.New("connection reset")

	run := func(first io.Reader, call func(context.Context, []byte) (io.ReadCloser, humane.Error)) ([]byte, error) {
		answer := intercept.New(searcher()).Run(t.Context(), intercept.Turn{Body: []byte(request), First: io.NopCloser(first), Stream: true, Call: call})
		defer func() { _ = answer.Close() }()

		return io.ReadAll(answer)
	}

	content, readErr := run(io.MultiReader(bytes.NewReader(search[:900]), iotest.ErrReader(broken)), nil)
	if !errors.Is(readErr, broken) || bytes.Contains(content, []byte("message_stop")) {
		t.Errorf("a broken stream gave %v", readErr)
	}

	refusal := humane.New("The budget is used up.", "Wait.")

	content, readErr = run(bytes.NewReader(search), func(context.Context, []byte) (io.ReadCloser, humane.Error) { return nil, refusal })
	if !errors.Is(readErr, refusal) || bytes.Contains(content, []byte("message_stop")) || !bytes.Contains(content, []byte("web_search_tool_result")) {
		t.Errorf("a refused call gave %v", readErr)
	}
}

// TestClose checks that nothing is left behind when the client goes away.
func TestClose(t *testing.T) {
	t.Parallel()

	silent, _ := io.Pipe()
	answer := intercept.New(searcher()).Run(t.Context(), intercept.Turn{First: silent, Stream: true})

	closed := make(chan struct{})

	go func() {
		_ = answer.Close()
		close(closed)
	}()

	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("Close hangs while the upstream is silent")
	}

	// The context ends while nobody reads.
	ctx, cancel := context.WithCancel(t.Context())
	abandoned := intercept.New(searcher()).Run(ctx, intercept.Turn{First: io.NopCloser(bytes.NewReader(recorded(t, "plain")[0])), Stream: true})

	cancel()
	abandoned.Failures()
}

func BenchmarkStream(b *testing.B) {
	var answer bytes.Buffer

	first, readErr := os.ReadFile(filepath.Join("testdata", "plain", "upstream-1.sse"))
	if readErr != nil {
		b.Fatal(readErr)
	}

	delta := []byte("event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"some words \"}}\n\n")
	before, after, _ := bytes.Cut(first, []byte("event: content_block_stop"))

	answer.Write(before)
	answer.Write(bytes.Repeat(delta, 2000))
	answer.WriteString("event: content_block_stop")
	answer.Write(after)

	b.SetBytes(int64(answer.Len()))
	b.ReportAllocs()

	for b.Loop() {
		reader := intercept.New(searcher()).Run(b.Context(), intercept.Turn{First: io.NopCloser(bytes.NewReader(answer.Bytes())), Stream: true})
		if _, copyErr := io.Copy(io.Discard, reader); copyErr != nil {
			b.Fatal(copyErr)
		}
	}
}
