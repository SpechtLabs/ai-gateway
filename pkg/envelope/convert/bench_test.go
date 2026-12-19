package convert_test

import (
	"strings"
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/envelope/convert"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
)

// conversation returns about 400 KB of messages, with an encrypted item in
// between every few of them.
func conversation(tb testing.TB, encrypted string) []byte {
	tb.Helper()

	message := `{"type":"message","role":"user","content":[{"type":"input_text","text":"` + strings.Repeat(`func main() {\n\tfmt.Println(\"hello\")\n}\n`, 45) + `"}]}`

	var items []string

	for index := range 200 {
		items = append(items, message)
		if index%4 == 0 && encrypted != "" {
			items = append(items, encrypted)
		}
	}

	return []byte(fill(tb, `{"model":"m","input":[`+strings.Join(items, ",")+`]}`))
}

func BenchmarkRequest(b *testing.B) {
	cases := []struct {
		name string
		item string
	}{
		{name: "nothing encrypted"},
		{name: "own reasoning", item: `{"type":"reasoning","summary":[],"encrypted_content":"<bedrock>"}`},
		{name: "foreign reasoning", item: `{"type":"reasoning","summary":[],"encrypted_content":"<foundry>"}`},
	}

	for _, bc := range cases {
		b.Run(bc.name, func(b *testing.B) {
			request := convert.Request{Format: protocol.FormatResponses, Body: conversation(b, bc.item), UserID: "eva", Target: bedrock()}
			converter := convert.New(newSealer("k"))

			b.SetBytes(int64(len(request.Body)))
			b.ReportAllocs()

			for b.Loop() {
				if _, _, convertErr := converter.Request(request); convertErr != nil {
					b.Fatal(convertErr)
				}
			}
		})
	}
}

func BenchmarkStreamEvent(b *testing.B) {
	event := []byte("event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"hello\"}\n\n")
	answer := newAnswer()

	b.ReportAllocs()

	for b.Loop() {
		answer.Feed(event)
	}
}
