package convert_test

import (
	"regexp"
	"strings"
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/envelope/convert"
	"github.com/spechtlabs/ai-gateway/pkg/envelope/seal"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
)

func sealedPattern() *regexp.Regexp {
	return regexp.MustCompile(`aigw\.sealed\.v1\.k\.[A-Za-z0-9_-]+`)
}

// reveal replaces every sealed value by its payload in angle brackets.
func reveal(tb testing.TB, text string) string {
	tb.Helper()

	return sealedPattern().ReplaceAllStringFunc(text, func(value string) string {
		content, openErr := newSealer("k").Open(value, "eva")
		if openErr != nil || content.Origin != bedrock() {
			tb.Fatalf("%v %v", content.Origin, openErr)
		}

		if content.Summary != "" {
			return "<" + content.Payload + " + " + content.Summary + ">"
		}

		return "<" + content.Payload + ">"
	})
}

func newAnswer() *convert.Answer {
	return convert.New(newSealer("k")).Answer(convert.AnswerOptions{
		Origin: bedrock(), UserID: "eva", Summary: func() string { return "sum" }, PlainTools: []string{"send_message"},
	})
}

func TestWhole(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		body string
		want string
	}{
		{name: "nothing to do", body: `{"output":[ {"type":"message"} ]}`},
		{name: "broken JSON", body: `{"encrypted_content":"a"`},
		{name: "null and empty", body: `{"output":[{"encrypted_content":null},{"encrypted_content":""}]}`},
		{
			name: "any depth, rest unchanged",
			body: `{ "output":[{"type":"reasoning","encrypted_content" : "gA=="},{"type":"new","x":[{"encrypted_content":"gB"}],"t":"\u00e9<"}]}`,
			want: `{ "output":[{"type":"reasoning","encrypted_content" : "<gA==>"},{"type":"new","x":[{"encrypted_content":"<gB>"}],"t":"\u00e9<"}]}`,
		},
		{
			name: "compaction carries the summary",
			body: `{"output":[{"type":"compaction","encrypted_content":"gC"},{"type":"reasoning","encrypted_content":"gA"}]}`,
			want: `{"output":[{"type":"compaction","encrypted_content":"<gC + sum>"},{"type":"reasoning","encrypted_content":"<gA>"}]}`,
		},
		{
			name: "named arguments",
			body: `{"output":[{"type":"function_call","arguments":"{\"target\":\"/r\",\"message\":\"gM\"}","encrypted_function_args":["message","missing"]}]}`,
			want: `{"output":[{"type":"function_call","arguments":"{\"target\":\"/r\",\"message\":\"<gM>\"}","encrypted_function_args":["message","missing"]}]}`,
		},
		{
			name: "plain calls are marked",
			body: `{"output":[{"type":"function_call","namespace":"collaboration","name":"send_message","arguments":"{}"},{"type":"function_call","name":"send_message","arguments":"{}"},{"type":"function_call","namespace":"collaboration","name":"send_message","encrypted_function_args":null}]}`,
			want: `{"output":[{"type":"function_call","namespace":"collaboration","name":"send_message","arguments":"{}","encrypted_function_args":[]},{"type":"function_call","name":"send_message","arguments":"{}"},{"type":"function_call","namespace":"collaboration","name":"send_message","encrypted_function_args":[]}]}`,
		},
		{
			name: "a provider that encrypts anyway",
			body: `{"output":[{"type":"function_call","namespace":"collaboration","name":"send_message","arguments":"{\"message\":\"gM\"}","encrypted_function_args":["message"]}]}`,
			want: `{"output":[{"type":"function_call","namespace":"collaboration","name":"send_message","arguments":"{\"message\":\"<gM>\"}","encrypted_function_args":["message"]}]}`,
		},
		{
			name: "only translated thinking is sealed",
			body: `{"content":[{"type":"redacted_thinking","data":"EmwK"},{"type":"redacted_thinking","data":"aigw.gpt.v1:gA"},{"type":"thinking","signature":"aigw.gpt.v1:gB"}]}`,
			want: `{"content":[{"type":"redacted_thinking","data":"EmwK"},{"type":"redacted_thinking","data":"<aigw.gpt.v1:gA>"},{"type":"thinking","signature":"<aigw.gpt.v1:gB>"}]}`,
		},
		{
			name: "what the model passes to a tool is not ours",
			body: `{"content":[{"type":"tool_use","input":{"encrypted_content":"x"}}],"tools":[{"encrypted_content":"x"}]}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			want := tc.want
			if want == "" {
				want = tc.body
			}

			whole, sealErr := newAnswer().Whole([]byte(tc.body))
			if sealErr != nil {
				t.Fatal(sealErr)
			}

			if got := reveal(t, string(whole)); got != want {
				t.Errorf("Whole\n got %s\nwant %s", got, want)
			}
		})
	}
}

const codexStream = "event: response.output_item.added\r\n" +
	`data: {"type":"response.output_item.added","item":{"type":"function_call","id":"fc_1","arguments":"","encrypted_function_args":["message"]}}` + "\r\n\r\n" +
	": keep-alive\n\n" +
	`data:{"type":"response.function_call_arguments.done","item_id":"fc_1","arguments":"{\"message\":\"gM\"}"}` + "\n\n" +
	`data: {"type":"response.output_item.done","item":{"type":"reasoning","encrypted_content":"gA=="}}` + "\n\n" +
	`data: {"type":"response.output_item.done","item":{"type":"function_call","id":"fc_1","arguments":"{\"message\":\"gM\"}","encrypted_function_args":["message"]}}` + "\n\n" +
	`data: {"type":"response.completed","response":{"output":[{"type":"reasoning","encrypted_content":"gA=="},{"type":"function_call","id":"fc_1","arguments":"{\"message\":\"gM\"}","encrypted_function_args":["message"]}]}}  ` + "\n\n" +
	"data: [DONE]"

func TestStreamAtEveryCut(t *testing.T) {
	t.Parallel()

	want := strings.NewReplacer(`"gA=="`, `"<gA==>"`, `\"gM\"`, `\"<gM>\"`).Replace(codexStream)

	for size := 1; size <= len(codexStream); size += 1 + size/8 {
		answer := newAnswer()

		var got []byte
		for start := 0; start < len(codexStream); start += size {
			got = append(got, answer.Feed([]byte(codexStream[start:min(start+size, len(codexStream))]))...)
		}

		got = append(got, answer.Close()...)

		if revealed := reveal(t, string(got)); revealed != want {
			t.Fatalf("in pieces of %d\n got %s\nwant %s", size, revealed, want)
		}

		different := map[string]struct{}{}
		for _, value := range sealedPattern().FindAllString(string(got), -1) {
			different[value] = struct{}{}
		}

		if len(different) != 2 || answer.Sealed() != 2 {
			t.Errorf("%d envelopes for 2 values", len(different))
		}
	}
}

func TestSummaryIsMadeOnce(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		body     string
		summary  string
		calls    int
		found    bool
		portable bool
	}{
		{name: "no compaction", body: `{"type":"reasoning","encrypted_content":"a"}`, summary: "s"},
		{name: "compaction", body: `[{"type":"compaction","encrypted_content":"a"},{"type":"compaction","encrypted_content":"b"},{"type":"compaction","encrypted_content":"a"}]`, summary: "s", calls: 1, found: true, portable: true},
		{name: "failed summary", body: `{"type":"compaction","encrypted_content":"a"}`, calls: 1, found: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			calls := 0
			answer := convert.New(newSealer("k")).Answer(convert.AnswerOptions{UserID: "eva", Summary: func() string {
				calls++

				return tc.summary
			}})

			if _, sealErr := answer.Whole([]byte(tc.body)); sealErr != nil {
				t.Fatal(sealErr)
			}

			found, portable := answer.Compacted()
			if calls != tc.calls || found != tc.found || portable != tc.portable {
				t.Errorf("calls %d, found %t, portable %t", calls, found, portable)
			}
		})
	}
}

// Without a key the content must not reach the client as it is.
func TestWithoutKey(t *testing.T) {
	t.Parallel()

	answer := convert.New(newSealer("k-.")).Answer(convert.AnswerOptions{UserID: "eva"})

	whole, sealErr := answer.Whole([]byte(`{"encrypted_content":"gAAA"}`))
	if sealErr == nil || answer.Err() == nil || strings.Contains(string(whole), "gAAA") {
		t.Errorf("Whole = %s, %v", whole, sealErr)
	}
}

// What an answer seals has to come back as it was.
func TestAnswerAndNextRequest(t *testing.T) {
	t.Parallel()

	output := `{"type":"reasoning","summary":[],"encrypted_content":"gA=="},{"type":"function_call","arguments":"{\"message\":\"g\\\"M\\n\"}","encrypted_function_args":["message"]},{"type":"compaction","encrypted_content":"gC"}`

	whole, sealErr := newAnswer().Whole([]byte(`{"input":[` + output + `]}`))
	if sealErr != nil {
		t.Fatal(sealErr)
	}

	if strings.Contains(string(whole), "gA==") || !strings.Contains(string(whole), seal.Prefix) {
		t.Fatalf("not sealed: %s", whole)
	}

	opened, report, convertErr := convert.New(newSealer("k")).Request(convert.Request{
		Format: protocol.FormatResponses, Body: whole, UserID: "eva", Target: bedrock(),
	})
	if convertErr != nil || string(opened) != `{"input":[`+output+`]}` || report.Opened != 3 {
		t.Errorf("Request = %s, %+v, %v", opened, report, convertErr)
	}
}
