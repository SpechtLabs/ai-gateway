package keep_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/gateway/keep"
	"github.com/spechtlabs/ai-gateway/pkg/guard/secret"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/state/mocks"
)

// discard is a client that throws the answer away.
type discard struct {
	header http.Header
}

func (writer *discard) Header() http.Header     { return writer.header }
func (*discard) Write(part []byte) (int, error) { return len(part), nil }
func (*discard) WriteHeader(int)                {}

// BenchmarkStoredContent measures what `store.content` costs a request, in
// its two parts. "before the answer ends" is what runs while the client
// waits: the copy of the request and of every piece of the stream. "after
// the handler returned" is the rest, which no client waits for: putting
// the stream together, cutting or redacting, sealing, and handing over to
// a Redis that answers at once. The long request is a conversation of
// about 400 kB, which is cut to the default limit of 256 KiB.
func BenchmarkStoredContent(b *testing.B) {
	turn := `{"role":"user","content":[{"type":"text","text":"` + strings.Repeat(`some code and \"text\" `, 180) + `"}]},`
	long := `{"model":"opus","stream":true,"max_tokens":64000,"messages":[` + strings.TrimSuffix(strings.Repeat(turn, 100), ",") + `]}`
	short := `{"model":"opus","stream":true,"max_tokens":100,"messages":[{"role":"user","content":"Say hello."}]}`

	event := "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"some words of an answer \"}}\n\n"
	head := "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_1\",\"role\":\"assistant\",\"content\":[]}}\n\n" +
		"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n"
	tail := "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"

	const events, limit = 400, 262144

	first, piece, last := []byte(head), []byte(event), []byte(tail)

	header := http.Header{"User-Agent": {"a-program/1.0"}, "Anthropic-Version": {"2023-06-01"}, "Authorization": {"Bearer token"}}
	received := time.Date(2026, 5, 4, 10, 0, 0, 0, time.UTC)

	for _, mode := range []string{config.ContentFull, config.ContentRedacted} {
		for name, body := range map[string]string{"short": short, "long": long} {
			keeper := keep.New(&mocks.Contents{}, sealing(), mode, limit, keep.WithScanner(secret.New([]byte("a key of the benchmark"))))
			request := keep.Request{ID: "request-1", ReceivedAt: received, User: "entra:eva", Names: []string{"Eva Example"}, Format: protocol.FormatMessages, Body: []byte(body), Header: header}

			during := func() *keep.Record {
				record := keeper.Begin(request)
				writer := record.Writer(&discard{header: http.Header{}})

				_, _ = writer.Write(first)
				for range events {
					_, _ = writer.Write(piece)
				}

				_, _ = writer.Write(last)

				return record
			}

			b.Run(mode+"/"+name+"/before the answer ends", func(b *testing.B) {
				b.ReportAllocs()

				for b.Loop() {
					during()
				}
			})

			b.Run(mode+"/"+name+"/after the handler returned", func(b *testing.B) {
				b.ReportAllocs()

				for b.Loop() {
					b.StopTimer()
					record := during()
					b.StartTimer()

					record.End(context.Background())
					keeper.Wait(context.Background())
				}
			})
		}
	}
}
