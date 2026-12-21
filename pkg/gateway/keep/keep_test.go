package keep_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/envelope/keyring"
	"github.com/spechtlabs/ai-gateway/pkg/envelope/locker"
	"github.com/spechtlabs/ai-gateway/pkg/gateway/keep"
	"github.com/spechtlabs/ai-gateway/pkg/guard/secret"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/state"
	"github.com/spechtlabs/ai-gateway/pkg/state/mocks"
)

func TestNew(t *testing.T) {
	t.Parallel()

	scanner := secret.New([]byte("a key of the test"))

	cases := []struct {
		name    string
		mode    string
		limit   int
		scanner *secret.Scanner
		locker  *locker.Locker
		want    bool
	}{
		{name: "none keeps nothing", mode: config.ContentNone, limit: 1000, scanner: scanner, locker: sealing()},
		{name: "no mode keeps nothing", limit: 1000, scanner: scanner, locker: sealing()},
		{name: "an unknown mode keeps nothing", mode: "everything", limit: 1000, scanner: scanner, locker: sealing()},
		{name: "full", mode: config.ContentFull, limit: 1000, locker: sealing(), want: true},
		{name: "full without a limit keeps nothing", mode: config.ContentFull, locker: sealing()},
		{name: "full without a way to seal keeps nothing", mode: config.ContentFull, limit: 1000},
		{name: "redacted", mode: config.ContentRedacted, limit: 1000, scanner: scanner, locker: sealing(), want: true},
		{name: "redacted without a scanner keeps nothing", mode: config.ContentRedacted, limit: 1000, locker: sealing()},
		{name: "redacted without a way to seal keeps nothing", mode: config.ContentRedacted, limit: 1000, scanner: scanner},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			keeper := keep.New(&mocks.Contents{}, tc.locker, tc.mode, tc.limit, keep.WithScanner(tc.scanner))
			if (keeper != nil) != tc.want {
				t.Errorf("New(%q) = %v, want a keeper: %v", tc.mode, keeper, tc.want)
			}
		})
	}
}

// TestNothing proves that code which keeps nothing needs no checks.
func TestNothing(t *testing.T) {
	t.Parallel()

	var keeper *keep.Keeper

	record := keeper.Begin(keep.Request{ID: "r", Body: []byte(`{}`)})
	record.Forwarded(protocol.FormatMessages, []byte(`{}`), []byte(`{}`))

	writer := httptest.NewRecorder()
	if record.Writer(writer) != http.ResponseWriter(writer) {
		t.Error("Writer() wraps the writer, though nothing is kept")
	}

	record.End(context.Background())
}

// sealing returns the locker of the tests.
func sealing() *locker.Locker {
	return locker.New(keyring.New("test", []keyring.Key{{ID: "test", Secret: bytes.Repeat([]byte{7}, keyring.KeySize)}}))
}

func TestKeep(t *testing.T) {
	t.Parallel()

	const (
		prompt = `{"model":"small","messages":[{"role":"user","content":"Write to eva.example@example.com about the launch."}]}`
		stream = "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_1\",\"role\":\"assistant\",\"content\":[]}}\n\n" +
			"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n" +
			"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"Done, \"}}\n\n" +
			"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"it is sent.\"}}\n\n" +
			"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"
	)

	cases := []struct {
		name      string
		mode      string
		limit     int
		body      string
		forwarded string
		format    protocol.Format
		answer    []string
		check     func(t *testing.T, content state.Content)
	}{
		{
			name: "full keeps the request, what the provider got and the answer", mode: config.ContentFull, limit: 10_000,
			body: prompt, forwarded: `{"model":"provider-model","input":[]}`, format: protocol.FormatResponses, answer: []string{`{"id":"msg_1",`, `"content":[]}`},
			check: func(t *testing.T, content state.Content) {
				t.Helper()

				if content.Sent.Text != prompt || content.Sent.Truncated || content.Sent.Format != "messages" {
					t.Errorf("sent = %+v, want the request as it came", content.Sent)
				}

				if content.Forwarded == nil || content.Forwarded.Format != "responses" || !strings.Contains(content.Forwarded.Text, "provider-model") {
					t.Errorf("forwarded = %+v, want what the provider got", content.Forwarded)
				}

				if content.Answer == nil || content.Answer.Text != `{"id":"msg_1","content":[]}` {
					t.Errorf("answer = %+v, want the answer as the client got it", content.Answer)
				}
			},
		},
		{
			name: "a request that went on unchanged is kept once", mode: config.ContentFull, limit: 10_000,
			body: prompt, forwarded: prompt, format: protocol.FormatMessages,
			check: func(t *testing.T, content state.Content) {
				t.Helper()

				if content.Forwarded != nil {
					t.Errorf("forwarded = %+v, want nothing: it is the request", content.Forwarded)
				}

				if content.Answer != nil {
					t.Errorf("answer = %+v, want none: nothing was written", content.Answer)
				}
			},
		},
		{
			name: "a long request is cut inside its texts and stays JSON", mode: config.ContentFull, limit: 40, body: prompt,
			check: func(t *testing.T, content state.Content) {
				t.Helper()

				want := `{"model":"small","messages":[{"role":"user","content":"Write to eva.example@example.co[CUT]"}]}`
				if !content.Sent.Truncated || content.Sent.Bytes != len(prompt) || content.Sent.Text != want || !json.Valid([]byte(content.Sent.Text)) {
					t.Errorf("sent = %+v, want %s, marked, with its %d bytes", content.Sent, want, len(prompt))
				}
			},
		},
		{
			name: "a cut never splits a character", mode: config.ContentFull, limit: 3, body: `{"text":"zwölf Bäume"}`,
			check: func(t *testing.T, content state.Content) {
				t.Helper()

				if content.Sent.Text != `{"text":"zw[CUT]"}` {
					t.Errorf("sent = %q, want it to end before the ö", content.Sent.Text)
				}
			},
		},
		{
			name: "a long request that is no JSON ends early", mode: config.ContentFull, limit: 9, body: `zwölf Bäume stehen da`,
			check: func(t *testing.T, content state.Content) {
				t.Helper()

				if !content.Sent.Truncated || content.Sent.Text != `zwölf B` {
					t.Errorf("sent = %+v, want its start, without half a character", content.Sent)
				}
			},
		},
		{
			name: "fields without end stop the body early", mode: config.ContentFull, limit: 20, body: `{"a":[` + strings.Repeat(`{"b":1},`, 200) + `{}]}`,
			check: func(t *testing.T, content state.Content) {
				t.Helper()

				if !content.Sent.Truncated || len(content.Sent.Text) != 1064 {
					t.Errorf("sent = %+v, want 1064 bytes, marked", content.Sent)
				}
			},
		},
		{
			name: "a stream is kept as its final message", mode: config.ContentFull, limit: 10_000, body: prompt, answer: []string{stream[:90], stream[90:]},
			check: func(t *testing.T, content state.Content) {
				t.Helper()

				var message struct {
					ID      string `json:"id"`
					Content []struct {
						Text string `json:"text"`
					} `json:"content"`
				}

				if content.Answer == nil || json.Unmarshal([]byte(content.Answer.Text), &message) != nil || message.ID != "msg_1" || len(message.Content) != 1 || message.Content[0].Text != "Done, it is sent." {
					t.Errorf("answer = %+v, want the message put together", content.Answer)
				}
			},
		},
		{
			name: "redacted keeps no address and no name of the caller", mode: config.ContentRedacted, limit: 10_000, body: prompt, answer: []string{`{"content":"Eva will be told."}`},
			check: func(t *testing.T, content state.Content) {
				t.Helper()

				whole, _ := json.Marshal(content)
				for _, personal := range []string{"eva.example@example.com", "Eva"} {
					if strings.Contains(string(whole), personal) {
						t.Errorf("the content holds %q: %s", personal, whole)
					}
				}

				if !strings.Contains(content.Sent.Text, "about the launch") {
					t.Errorf("sent = %q, want the rest of the prompt kept", content.Sent.Text)
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			contents := &mocks.Contents{}
			keeper := keep.New(contents, sealing(), tc.mode, tc.limit, keep.WithScanner(secret.New([]byte("a key of the test"))))

			header := http.Header{}
			header.Set("Authorization", "Bearer secret-token")
			header.Set("X-Api-Key", "secret-key")
			header.Set("Cookie", "session=secret")
			header.Set("X-Forwarded-For", "203.0.113.7")
			header.Set("X-Forwarded-Host", "gateway.example.com")
			header.Set("Forwarded", "for=203.0.113.7")
			header.Set("X-Real-Ip", "203.0.113.7")
			header.Set("Via", "1.1 proxy")
			header.Set("X-Envoy-External-Address", "203.0.113.7")
			header.Set("Anthropic-Beta", "context-1m")
			header.Set("User-Agent", "a-program/1.0")

			received := time.Date(2026, 5, 4, 10, 0, 0, 0, time.UTC)
			record := keeper.Begin(keep.Request{ID: "request-1", ReceivedAt: received, User: "entra:eva", Names: []string{"Eva Example", "eva"}, Format: protocol.FormatMessages, Body: []byte(tc.body), Header: header})

			if tc.forwarded != "" {
				record.Forwarded(tc.format, []byte(tc.forwarded), []byte(tc.body))
			}

			writer := httptest.NewRecorder()
			answering := record.Writer(writer)

			for _, part := range tc.answer {
				if _, writeErr := answering.Write([]byte(part)); writeErr != nil {
					t.Fatalf("Write() = %v", writeErr)
				}
			}

			record.End(context.Background())
			keeper.Wait(context.Background())

			if writer.Body.String() != strings.Join(tc.answer, "") {
				t.Errorf("the client got %q, want every byte of the answer", writer.Body.String())
			}

			waiting, _ := contents.Waiting(context.Background(), 10)
			if len(waiting) != 1 {
				t.Fatalf("%d contents were handed over, want 1", len(waiting))
			}

			// What left the process is sealed.
			if handed := waiting[0].Content; handed.Sealed == "" || handed.Sent.Text != "" || handed.Sent.Headers != nil || handed.Answer != nil {
				t.Fatalf("handed over = %+v, want only sealed bodies", handed)
			}

			content, openErr := sealing().Open(waiting[0].Content)
			if openErr != nil {
				t.Fatalf("Open() = %v", openErr)
			}

			if content.RequestID != "request-1" || content.User != "entra:eva" || !content.StartedAt.Equal(received) {
				t.Errorf("content = %+v, want it to name the request, the user and the time", content)
			}

			headers := content.Sent.Headers
			if len(headers) != 2 || headers["Anthropic-Beta"] == nil || headers["User-Agent"] == nil {
				t.Errorf("headers = %v, want the two that are no credential and no proxy's", headers)
			}

			tc.check(t, content)
		})
	}
}

// TestKeepFails proves that content which can't be handed over costs
// nothing else.
func TestKeepFails(t *testing.T) {
	t.Parallel()

	contents := &mocks.Contents{Problem: humane.New("Redis is away.", "Start it.")}
	keeper := keep.New(contents, sealing(), config.ContentFull, 1000)

	record := keeper.Begin(keep.Request{ID: "request-1", Format: protocol.FormatMessages, Body: []byte(`{}`)})
	writer := httptest.NewRecorder()

	if _, writeErr := record.Writer(writer).Write([]byte("answer")); writeErr != nil || writer.Body.String() != "answer" {
		t.Errorf("Write() = %v with %q, want the answer written", writeErr, writer.Body.String())
	}

	record.End(context.Background())
	keeper.Wait(context.Background())
}

// TestUnsealedContentIsNotKept proves that content which can't be sealed
// never leaves the process.
func TestUnsealedContentIsNotKept(t *testing.T) {
	t.Parallel()

	contents := &mocks.Contents{}
	broken := locker.New(keyring.New("missing", nil))
	keeper := keep.New(contents, broken, config.ContentFull, 1000)

	record := keeper.Begin(keep.Request{ID: "request-1", Format: protocol.FormatMessages, Body: []byte(`{"a":"b"}`)})
	record.End(context.Background())
	keeper.Wait(context.Background())

	if waiting, _ := contents.Waiting(context.Background(), 10); len(waiting) != 0 {
		t.Errorf("handed over = %+v, want nothing", waiting)
	}
}

// slow is a Redis that answers when the test lets it.
type slow struct {
	mocks.Contents

	release chan struct{}
}

func (slow *slow) Keep(ctx context.Context, content state.Content) humane.Error {
	<-slow.release

	return slow.Contents.Keep(ctx, content)
}

// TestEndDoesNotWait proves that ending a request never waits for Redis,
// that Wait does, and that content beyond what may be on its way at once is
// dropped instead of held.
func TestEndDoesNotWait(t *testing.T) {
	t.Parallel()

	contents := &slow{release: make(chan struct{})}
	keeper := keep.New(contents, sealing(), config.ContentFull, 1000)

	const sent = 200

	ended := make(chan struct{})

	go func() {
		defer close(ended)

		for range sent {
			keeper.Begin(keep.Request{ID: "request", Format: protocol.FormatMessages, Body: []byte(`{}`)}).End(context.Background())
		}
	}()

	select {
	case <-ended:
	case <-time.After(10 * time.Second):
		t.Fatal("End() waits for Redis")
	}

	waited, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	keeper.Wait(waited)

	if waited.Err() == nil {
		t.Error("Wait() returned while Redis had not answered")
	}

	close(contents.release)
	keeper.Wait(context.Background())

	waiting, _ := contents.Waiting(context.Background(), sent)
	if len(waiting) == 0 || len(waiting) >= sent {
		t.Errorf("%d of %d contents were handed over, want some and not all", len(waiting), sent)
	}
}
