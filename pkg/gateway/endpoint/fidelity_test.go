package endpoint_test

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/provider"
)

// A stream as Anthropic could send it after a release the gateway knows
// nothing about: an event type, a content block type, a delta type and
// fields that didn't exist when this was written, next to a comment, a
// ping, Windows line ends and spacing a JSON encoder would not keep.
const futureStream = "event: message_start\n" +
	`data: {"type":"message_start","message":{"id":"msg_1","future_field":{"a":[1,2.50,{"b":null}]},"usage":{"input_tokens":10,"output_tokens":1,"future_tokens":7}}}` + "\n\n" +
	": a comment\n\n" +
	"event: ping\n" + `data: {"type": "ping"}` + "\n\n" +
	"event: content_block_start\n" +
	`data: {"type":"content_block_start","index":0,"content_block":{"type":"future_block_2027","payload":{"x":"é😀"},"citations":[]}}` + "\n\n" +
	"event: content_block_delta\r\n" +
	`data: {"type":"content_block_delta","index":0,"delta":{"type":"future_delta","partial":"abc"}}` + "\r\n\r\n" +
	"event: future_event\n" + `data:   {"type":"future_event",  "anything":true}` + "\n\n" +
	"event: message_delta\n" +
	`data: {"type":"message_delta","delta":{"stop_reason":"future_reason","stop_details":{"k":"v"}},"usage":{"output_tokens":42,"cache_read_input_tokens":3}}` + "\n\n" +
	"event: message_stop\n" + `data: {"type":"message_stop"}` + "\n\n"

// pieces is a body that arrives in the given pieces.
type pieces struct {
	rest [][]byte
}

func (pieces *pieces) Read(buffer []byte) (int, error) {
	if len(pieces.rest) == 0 {
		return 0, io.EOF
	}

	count := copy(buffer, pieces.rest[0])
	pieces.rest = pieces.rest[1:]

	return count, nil
}

// cut splits text into pieces of a size, which lands in the middle of
// lines, of JSON strings and of characters of several bytes.
func cut(text string, size int) [][]byte {
	var parts [][]byte
	for start := 0; start < len(text); start += size {
		parts = append(parts, []byte(text[start:min(start+size, len(text))]))
	}

	return parts
}

// writes records what a client receives and when the gateway flushed.
type writes struct {
	*httptest.ResponseRecorder

	flushes int
}

func (writes *writes) Flush() { writes.flushes++ }

func streaming(parts [][]byte) func(context.Context, provider.Call) (*provider.Response, humane.Error) {
	return func(context.Context, provider.Call) (*provider.Response, humane.Error) {
		header := http.Header{"Content-Type": {"text/event-stream"}, "Anthropic-Future-Header": {"kept"}, "Request-Id": {"req_upstream"}}

		return &provider.Response{Status: http.StatusOK, Header: header, Body: io.NopCloser(&pieces{rest: parts})}, nil
	}
}

// The client gets the bytes of the provider, whatever they mean and however
// they were cut, and the gateway still reads the usage out of them.
func TestStreamArrivesUnchanged(t *testing.T) {
	t.Parallel()

	for _, size := range []int{1, 7, 64, 333, len(futureStream)} {
		gateway := newGateway(t, streaming(cut(futureStream, size)))

		request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/messages", strings.NewReader(prompt("opus", `,"stream":true`)))
		request.Header.Set("Authorization", "Bearer other-"+tokenMarker)

		client := &writes{ResponseRecorder: httptest.NewRecorder()}
		gateway.handler.ServeHTTP(client, request)

		if got := client.Body.String(); got != futureStream {
			t.Errorf("pieces of %d bytes: the stream changed:\n%q\nwant\n%q", size, got, futureStream)
		}

		if client.Header().Get("Anthropic-Future-Header") != "kept" || client.Header().Get("Request-Id") != "req_upstream" {
			t.Errorf("pieces of %d bytes: headers of the provider are missing: %v", size, client.Header())
		}

		// Every piece goes out when it comes in. Nothing waits for the end.
		if want := len(cut(futureStream, size)); client.flushes != want {
			t.Errorf("pieces of %d bytes: %d flushes, want %d", size, client.flushes, want)
		}

		settled := gateway.store.Settlements()
		if len(settled) != 1 {
			t.Fatalf("pieces of %d bytes: %d settlements", size, len(settled))
		}

		if usage := settled[0].Event.Usage; usage.Input != 10 || usage.Output != 42 || usage.CacheRead != 3 {
			t.Errorf("pieces of %d bytes: usage = %+v, want the counts of message_delta", size, usage)
		}
	}
}

// A request with a beta the gateway has never heard of reaches the provider
// as the client wrote it: every beta header, and every byte of the body but
// the name of the model.
func TestRequestArrivesUnchanged(t *testing.T) {
	t.Parallel()

	const future = `,  "future_top_level":{"deep":[1,  2,{"x":1.0e3}]},"thinking":{"type":"future_mode","knob":true},` +
		`"tools":[{"type":"future_tool_20270101","name":"t","options":{"a":null}}],"system":[{"type":"future_block","source":{"kind":"new"}}]`

	gateway := newGateway(t, respond(200, "application/json", answered))

	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/messages", strings.NewReader(prompt("opus", future)))
	request.Header.Set("Authorization", "Bearer other-"+tokenMarker)
	request.Header.Add("Anthropic-Beta", "future-beta-2027-01-01,another-beta-2027-02-02")
	request.Header.Add("Anthropic-Beta", "third-beta-2027-03-03")
	request.Header.Set("Anthropic-Version", "2027-01-01")

	recorder := httptest.NewRecorder()
	gateway.handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", recorder.Code, recorder.Body)
	}

	call := gateway.upstream.Calls()[0]

	if got, want := string(call.Body), prompt("vendor/opus", future); got != want {
		t.Errorf("body = %s\nwant %s", got, want)
	}

	if got := call.Header.Values("Anthropic-Beta"); len(got) != 2 || got[0] != "future-beta-2027-01-01,another-beta-2027-02-02" || got[1] != "third-beta-2027-03-03" {
		t.Errorf("beta headers = %q", got)
	}

	if got := call.Header.Get("Anthropic-Version"); got != "2027-01-01" {
		t.Errorf("version = %q", got)
	}

	// An answer that is not a stream is passed on byte for byte as well.
	const whole = `{"type":"message",  "content":[{"type":"future_block_2027","payload":[1.0,null]}],"future":true,"usage":{"input_tokens":10,"output_tokens":5}}`

	other := newGateway(t, respond(200, "application/json", whole))
	if got := other.post(t, "other", prompt("opus", "")).Body.Bytes(); !bytes.Equal(got, []byte(whole)) {
		t.Errorf("answer = %s\nwant %s", got, whole)
	}
}

// A provider can fail after it started to answer. It then reports the error
// inside the stream, with status 200 on the outside. That is no success.
func TestErrorInsideStream(t *testing.T) {
	t.Parallel()

	const failed = "event: error\n" + `data: {"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}` + "\n\n"

	gateway := newGateway(t, streaming(cut(started+delta+failed, 4096)))

	recorder := gateway.post(t, "other", prompt("opus", `,"stream":true`))
	if got := recorder.Body.String(); !strings.HasPrefix(got, started+delta+failed) {
		t.Errorf("the client didn't get the provider's error: %q", got)
	}

	settled := gateway.store.Settlements()
	if len(settled) != 1 {
		t.Fatalf("%d settlements", len(settled))
	}

	event := settled[0].Event
	if event.Error == "" || event.Status == http.StatusOK {
		t.Errorf("recorded as status %d with error %q, want a failure", event.Status, event.Error)
	}

	if settled[0].Healthy {
		t.Error("the upstream counts as healthy")
	}
}
