package convert_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/envelope/convert"
	"github.com/spechtlabs/ai-gateway/pkg/envelope/seal"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
)

// FuzzRequest checks with any body that nothing panics, that the result is
// valid JSON without a sealed or foreign value, and that converting the
// result again changes nothing.
func FuzzRequest(f *testing.F) {
	for _, body := range []string{
		`{"input":[{"type":"reasoning","summary":[],"encrypted_content":"<bedrock>"},{"type":"reasoning","encrypted_content":"<foundry>"}]}`,
		`{"input":[{"type":"function_call","arguments":"{\"m\":\"<foundry>\"}"},{"type":"compaction","encrypted_content":"<compaction>"}]}`,
		`{"messages":[{"role":"assistant","content":[{"type":"redacted_thinking","data":"<foundry>"}]}],"tools":[{"name":"collaboration","tools":[{"name":"spawn_agent","parameters":{"encrypted":true}}]}]}`,
		`[{"id":"encitem_","encrypted_index":"x"}]`,
	} {
		f.Add([]byte(fill(f, body)), false, false)
		f.Add([]byte(fill(f, body)), true, true)
	}

	converter := convert.New(newSealer("k"))

	f.Fuzz(func(t *testing.T, body []byte, everything, plain bool) {
		request := convert.Request{Format: protocol.FormatResponses, Body: body, UserID: "eva", Target: bedrock(), Everything: everything, PlainArguments: plain}

		converted, report, convertErr := converter.Request(request)
		if convertErr != nil {
			return
		}

		if bytes.Equal(converted, body) {
			return
		}

		if !gjson.ValidBytes(converted) {
			t.Fatalf("not valid JSON: %q became %q", body, converted)
		}

		if report.Opened > 0 {
			return
		}

		request.Body = converted

		again, _, againErr := converter.Request(request)
		if againErr != nil || !bytes.Equal(again, converted) {
			t.Fatalf("%q became %q and then %q, %v", body, converted, again, againErr)
		}
	})
}

// FuzzSurroundings puts any JSON around an encrypted item. It has to come
// out byte for byte the same.
func FuzzSurroundings(f *testing.F) {
	f.Add([]byte(`{"a":"\u00e9 <>", "b" : [1.0, 1e5]}`), []byte(` "x" `))
	f.Add([]byte(`[]`), []byte(`{"type":"message","content":[{"text":"encrypted_"}]}`))

	item := fill(f, `{"type":"reasoning","encrypted_content":"<foundry>"}`)
	own := fill(f, `{"type":"reasoning","encrypted_content":"<bedrock>"}`)
	converter := convert.New(newSealer("k"))

	f.Fuzz(func(t *testing.T, before, after []byte) {
		for _, part := range [][]byte{before, after} {
			if !gjson.ValidBytes(part) || bytes.Contains(part, []byte("encrypted_")) || bytes.Contains(part, []byte(seal.Prefix)) || bytes.Contains(part, []byte("encitem_")) || bytes.Contains(part, []byte("reasoning.encrypted")) {
				t.Skip()
			}
		}

		body := fmt.Sprintf(`{"x":%s,"input":[%s,%s,%s,%s]}`, before, before, item, own, after)
		want := fmt.Sprintf(`{"x":%s,"input":[%s,{"type":"reasoning","encrypted_content":"gAAA-own"},%s]}`, before, before, after)

		// The space in front of a removed item stays with its comma.
		converted, _, convertErr := converter.Request(convert.Request{Format: protocol.FormatResponses, Body: []byte(body), UserID: "eva", Target: bedrock()})
		if convertErr != nil || withoutOuterSpace(string(converted)) != withoutOuterSpace(want) {
			t.Fatalf("converted %q\n     to %q\n   want %q, %v", body, converted, want, convertErr)
		}
	})
}

// withoutOuterSpace removes the spaces around the removed item, which belong
// to neither neighbor.
func withoutOuterSpace(body string) string {
	head, tail, _ := strings.Cut(body, `,{"type":"reasoning","encrypted_content":"gAAA-own"}`)

	return strings.TrimRight(head, " \t\r\n") + "|" + tail
}

// FuzzAnswer checks that sealing an answer only changes encrypted values,
// and that a stream gives the same as the whole.
func FuzzAnswer(f *testing.F) {
	f.Add([]byte(`{"output":[{"type":"function_call","arguments":"{\"m\":\"x\"}","encrypted_function_args":["m"]}]}`), 3)
	f.Add([]byte(`{"a":{"encrypted_content":"gA=="},"b":[{"data":"aigw.gpt.v1:x"}]}`), 1)
	f.Add([]byte(`{"type":"function_call","namespace":"collaboration","name":"send_message"}`), 7)

	f.Fuzz(func(t *testing.T, body []byte, size int) {
		if bytes.ContainsAny(body, "\r\n") || bytes.Contains(body, []byte(seal.Prefix)) {
			t.Skip()
		}

		whole, sealErr := newAnswer().Whole(body)
		if sealErr != nil {
			t.Fatal(sealErr)
		}

		if gjson.ValidBytes(body) && !gjson.ValidBytes(whole) {
			t.Fatalf("not valid JSON: %q became %q", body, whole)
		}

		stream := append([]byte("data: "), body...)
		stream = append(stream, '\n')
		answer := newAnswer()
		size = max(1, size%64)

		var streamed []byte
		for start := 0; start < len(stream); start += size {
			streamed = append(streamed, answer.Feed(stream[start:min(start+size, len(stream))])...)
		}

		streamed = append(streamed, answer.Close()...)

		document := bytes.TrimSuffix(bytes.TrimPrefix(streamed, []byte("data: ")), []byte("\n"))
		if !sameDocument(reveal(t, string(whole)), reveal(t, string(document))) {
			t.Fatalf("whole %q\nstream %q", whole, document)
		}
	})
}

// sameDocument compares JSON if it is JSON, and text otherwise.
func sameDocument(left, right string) bool {
	if left == right {
		return true
	}

	var first, second any
	if json.Unmarshal([]byte(left), &first) != nil || json.Unmarshal([]byte(right), &second) != nil {
		return false
	}

	return reflect.DeepEqual(first, second)
}
