package fallback_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/gateway/fallback"
	"github.com/spechtlabs/ai-gateway/pkg/protocol/scan"
)

// discard is a client that reads nothing.
type discard struct{ header http.Header }

func (discard discard) Header() http.Header     { return discard.header }
func (discard) Write(piece []byte) (int, error) { return len(piece), nil }
func (discard) WriteHeader(int)                 {}

// Every request in Anthropic's format is asked for its list. One without a
// list pays for a lookup.
func BenchmarkRead(b *testing.B) {
	conversation := strings.Repeat(`{"role":"user","content":"`+strings.Repeat("word ", 200)+`"},`, 50)

	for name, body := range map[string]string{
		"without_a_list": `{"model":"a","messages":[` + conversation[:len(conversation)-1] + `]}`,
		"with_a_list":    `{"model":"a","fallbacks":[{"model":"b"},{"model":"c"}],"messages":[` + conversation[:len(conversation)-1] + `]}`,
	} {
		object, parseErr := scan.Parse([]byte(body))
		if parseErr != nil {
			b.Fatal(parseErr)
		}

		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()

			for b.Loop() {
				fallback.Read(object)
			}
		})
	}
}

// A stream of 200 pieces of text through an attempt: the first model's,
// which is held until its first block and then passed on as it is, and a
// later model's, where every event is read and its place moved.
func BenchmarkAttempt(b *testing.B) {
	pieces := make([]string, 0, 206)
	pieces = append(pieces, started, ping, opened)

	for range 200 {
		pieces = append(pieces, said)
	}

	pieces = append(pieces, closed, done, stopped)

	for name, before := range map[string][]fallback.Refusal{"first_model": nil, "later_model": {{Model: "a", Category: "cyber"}}} {
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()

			for b.Loop() {
				attempt := fallback.NewAttempt(discard{header: http.Header{}}, "b", true, before)
				for _, piece := range pieces {
					_, _ = attempt.Write([]byte(piece))
				}

				if attempt.Finish() != fallback.Answered {
					b.Fatal("not answered")
				}
			}
		})
	}
}
