package translate_test

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/translate"
)

func convert(t testing.TB, client, upstream protocol.Format, body []byte) translate.Request {
	t.Helper()

	converted, problem := translate.NewRequest(translate.Direction{Client: client, Upstream: upstream}, body, optionsFor(upstream))
	if problem != nil {
		t.Fatal(problem)
	}

	return converted
}

// turnOf returns what a client adds per turn of an agent: what the model
// said and did, the results, and sometimes a note or a question.
func turnOf(format protocol.Format, turn int) []string {
	switch format {
	case protocol.FormatMessages:
		return []string{
			fmt.Sprintf(`{"role":"assistant","content":[{"type":"thinking","thinking":"t%[1]d","signature":"s%[1]d"},{"type":"text","text":"Step %[1]d."},{"type":"tool_use","id":"toolu_%[1]d","name":"Bash","input":{"command":"echo %[1]d"}}]}`, turn),
			fmt.Sprintf(`{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_%[1]d","content":"%[1]d"},{"type":"text","text":"Go on."}]}`, turn),
		}
	case protocol.FormatResponses:
		return []string{
			fmt.Sprintf(`{"type":"reasoning","id":"rs_%d","summary":[],"encrypted_content":"aigw.claude.v1:%s"}`, turn,
				base64.StdEncoding.EncodeToString(fmt.Appendf(nil, `{"type":"thinking","thinking":"","signature":"s%d"}`, turn))),
			fmt.Sprintf(`{"type":"message","role":"assistant","content":[{"type":"output_text","text":"Step %d."}]}`, turn),
			fmt.Sprintf(`{"type":"function_call","call_id":"call_%[1]d","name":"exec","arguments":"{\"cmd\":\"echo %[1]d\"}"}`, turn),
			fmt.Sprintf(`{"type":"custom_tool_call","call_id":"patch_%[1]d","name":"apply_patch","input":"patch %[1]d"}`, turn),
			fmt.Sprintf(`{"type":"function_call_output","call_id":"call_%[1]d","output":"%[1]d"}`, turn),
			fmt.Sprintf(`{"type":"custom_tool_call_output","call_id":"patch_%[1]d","output":"%[1]d"}`, turn),
			fmt.Sprintf(`{"type":"message","role":"developer","content":[{"type":"input_text","text":"Note %d."}]}`, turn),
		}
	case protocol.FormatChat, protocol.FormatSystemOne:
	}

	return []string{
		fmt.Sprintf(`{"role":"assistant","content":"Step %[1]d.","tool_calls":[{"id":"call_%[1]d","type":"function","function":{"name":"run","arguments":"{\"cmd\":\"echo %[1]d\"}"}}]}`, turn),
		fmt.Sprintf(`{"role":"tool","tool_call_id":"call_%[1]d","content":"%[1]d"}`, turn),
		`{"role":"system","content":"Keep going."}`,
	}
}

func conversation(format protocol.Format, turns int) []byte {
	entries := make([]string, 0, turns*8)
	entries = append(entries, `{"role":"user","content":"Start."}`)

	for turn := range turns {
		entries = append(entries, turnOf(format, turn)...)
	}

	list := strings.Join(entries, ",")

	switch format {
	case protocol.FormatMessages:
		return []byte(`{"model":"m","max_tokens":10,"system":"Be brief.","tools":[{"name":"Bash","input_schema":{"type":"object"}}],"messages":[` + list + `]}`)
	case protocol.FormatResponses:
		return []byte(`{"model":"m","instructions":"Be brief.","tools":[{"type":"function","name":"exec","parameters":{"type":"object"}},{"type":"custom","name":"apply_patch"}],"input":[` + list + `]}`)
	case protocol.FormatChat, protocol.FormatSystemOne:
	}

	return []byte(`{"model":"m","tools":[{"type":"function","function":{"name":"run","parameters":{"type":"object"}}}],"messages":[` + list + `]}`)
}

// TestPrefixStays checks that a longer conversation begins with the bytes of
// the shorter one. Otherwise the provider's prompt cache never matches.
func TestPrefixStays(t *testing.T) {
	t.Parallel()

	marker := regexp.MustCompile(`,"cache_control":\{"type":"ephemeral"\}`)

	for _, client := range formats() {
		for _, upstream := range formats() {
			if client == upstream {
				continue
			}

			t.Run(string(client)+"-"+string(upstream), func(t *testing.T) {
				t.Parallel()

				previous := []byte(nil)

				for turns := range 12 {
					body := conversation(client, turns)
					converted := convert(t, client, upstream, body).Body

					if again := convert(t, client, upstream, body).Body; !bytes.Equal(converted, again) {
						t.Fatal("the same request gives other bytes the second time")
					}

					if markers := len(marker.FindAll(converted, -1)); upstream == protocol.FormatMessages && (markers == 0 || markers > 4) {
						t.Errorf("%d cache markers after %d turns", markers, turns)
					}

					// The markers move with the conversation. They don't count for
					// the prefix.
					converted = marker.ReplaceAll(converted, nil)
					if !bytes.HasPrefix(converted, bytes.TrimSuffix(previous, []byte("]}"))) {
						t.Fatalf("turn %d changed the beginning\nbefore: %s\nafter:  %s", turns, previous, converted)
					}

					previous = converted
				}
			})
		}
	}
}

// TestClaudeReasoningSurvives sends an answer of Claude to Codex and its
// items back. Claude refuses blocks that differ in a single byte.
func TestClaudeReasoningSurvives(t *testing.T) {
	t.Parallel()

	blocks := []string{
		`{"type":"thinking","thinking":"a <b> & é  ","signature":"c2ln+/=","future_field":{"x":[1, 2]}}`,
		`{"type":"redacted_thinking","data":"b3BhcXVl"}`,
	}
	call := `{"type":"tool_use","id":"toolu_1","name":"get_weather","input":{"city":"Oslo"}}`
	body := `{"id":"msg_1","model":"m","stop_reason":"tool_use","usage":{},"content":[` + strings.Join(append(blocks, call), ",") + `]}`

	answer, wholeErr := newResponse(t, protocol.FormatResponses, protocol.FormatMessages).Whole([]byte(body))
	if wholeErr != nil {
		t.Fatal(wholeErr)
	}

	output := gjson.GetBytes(answer, "output").Raw
	next := `{"model":"m","input":[{"role":"user","content":"Hi."},` + output[1:len(output)-1] +
		`,{"type":"function_call_output","call_id":"toolu_1","output":"4"}]}`

	converted := convert(t, protocol.FormatResponses, protocol.FormatMessages, []byte(next))
	if want := strings.Join(append(blocks, call), ","); !strings.Contains(string(converted.Body), want) {
		t.Errorf("the blocks changed\nwant: %s\ngot:  %s", want, converted.Body)
	}
}

// TestStreamedReasoningSurvives does the same with a stream, where the block
// arrives in pieces.
func TestStreamedReasoningSurvives(t *testing.T) {
	t.Parallel()

	content, readErr := os.ReadFile(filepath.Join("testdata", "streams", "messages", "search.sse"))
	if readErr != nil {
		t.Fatal(readErr)
	}

	var items []string

	for _, current := range parseEvents(t, stream(newResponse(t, protocol.FormatResponses, protocol.FormatMessages), content, 100)) {
		if current.name == "response.output_item.done" {
			items = append(items, gjson.Get(current.data, "item").Raw)
		}
	}

	next := `{"model":"m","input":[{"role":"user","content":"Hi."},` + strings.Join(items, ",") + `,{"role":"user","content":"Thanks."}]}`
	converted := convert(t, protocol.FormatResponses, protocol.FormatMessages, []byte(next))

	blocks := gjson.GetBytes(converted.Body, "messages.1.content").Array()
	kinds := make([]string, 0, len(blocks))

	for _, block := range blocks {
		kinds = append(kinds, block.Get("type").String())
	}

	if got := strings.Join(kinds, " "); got != "text server_tool_use web_search_tool_result text" {
		t.Errorf("the answer came back as %s\n%s", got, converted.Body)
	}

	if query := gjson.GetBytes(converted.Body, "messages.1.content.1.input.query").String(); query != "go 1.27 release" {
		t.Errorf("the query is %q", query)
	}
}

// TestOpenAIReasoningSurvives sends an answer of GPT to Claude Code and the
// message back.
func TestOpenAIReasoningSurvives(t *testing.T) {
	t.Parallel()

	item := `{"id":"rs_1","type":"reasoning","summary":[], "encrypted_content":"gAAAA+/="}`
	body := `{"id":"resp_1","status":"completed","model":"m","usage":{},"output":[` + item +
		`,{"type":"function_call","call_id":"call_1","name":"get_weather","arguments":"{}"}]}`

	answer, wholeErr := newResponse(t, protocol.FormatMessages, protocol.FormatResponses).Whole([]byte(body))
	if wholeErr != nil {
		t.Fatal(wholeErr)
	}

	next := `{"model":"m","max_tokens":10,"messages":[{"role":"user","content":"Hi."},{"role":"assistant","content":` +
		gjson.GetBytes(answer, "content").Raw + `},{"role":"user","content":[{"type":"tool_result","tool_use_id":"call_1","content":"4"}]}]}`

	converted := convert(t, protocol.FormatMessages, protocol.FormatResponses, []byte(next))
	if want := item + `,{"type":"function_call","call_id":"call_1"`; !strings.Contains(string(converted.Body), want) {
		t.Errorf("the item changed\nwant: %s\ngot:  %s", want, converted.Body)
	}
}

func BenchmarkRequest(b *testing.B) {
	const turns = 200

	// With 2 KB more per turn, as a command prints, this is about 400 KB.
	output := strings.Repeat("ok  \\texample.com/repo/pkg\\n", 75)

	for _, client := range formats() {
		body := bytes.ReplaceAll(conversation(client, turns), []byte("Step "), []byte(output+"Step "))

		for _, upstream := range formats() {
			if client == upstream {
				continue
			}

			b.Run(string(client)+"-"+string(upstream), func(b *testing.B) {
				b.SetBytes(int64(len(body)))
				b.ReportAllocs()

				for b.Loop() {
					convert(b, client, upstream, body)
				}
			})
		}
	}
}

func BenchmarkStream(b *testing.B) {
	content, readErr := os.ReadFile(filepath.Join("testdata", "streams", "messages", "tools.sse"))
	if readErr != nil {
		b.Fatal(readErr)
	}

	options := responseOptions(b, protocol.FormatResponses, protocol.FormatMessages)

	b.SetBytes(int64(len(content)))
	b.ReportAllocs()

	for b.Loop() {
		response, problem := translate.NewResponse(
			translate.Direction{Client: protocol.FormatResponses, Upstream: protocol.FormatMessages}, options)
		if problem != nil {
			b.Fatal(problem)
		}

		stream(response, content, 1024)
	}
}
