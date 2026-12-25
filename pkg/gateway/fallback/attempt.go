package fallback

import (
	"bytes"
	"maps"
	"net/http"

	"github.com/tidwall/gjson"
)

// Outcome is how an attempt ended.
type Outcome string

// The outcomes.
const (
	// Answered means that the client has the answer, or is getting it.
	Answered Outcome = "answered"

	// Declined means that the model refused, and the client has nothing.
	Declined Outcome = "declined"

	// Failed means that there was no answer of the model to pass on: an
	// error, or a stream that broke off before it said anything. The
	// client has nothing.
	Failed Outcome = "failed"
)

const (
	typeRefusal = "refusal"
	typeStart   = "message_start"
	typeDelta   = "message_delta"
	blockStart  = "content_block_start"

	// eventEnd separates the events of a stream.
	eventEnd = "\n\n"
)

// Refusal is one model that declined.
type Refusal struct {
	// Model is the name the client gave it.
	Model string

	// Category is why, in the provider's word. It can be empty.
	Category string

	spent usage
}

// Attempt stands between the gateway and the client while one model
// answers. It holds the answer back until the model has either said
// something or declined, because a refusal that already reached the client
// can't be replaced by another model's answer.
//
// A stream is let through at its first block of content. From then on a
// refusal goes to the client as it is, as it does with Anthropic's SDKs.
// An answer that isn't a stream is held as a whole.
type Attempt struct {
	out    http.ResponseWriter
	model  string
	stream bool
	before []Refusal

	header  http.Header
	status  int
	held    bytes.Buffer
	scanned int
	passing bool
	ended   bool
	refusal *Refusal

	// spent and pending belong to an answer that is rewritten on its way.
	spent   usage
	pending []byte
}

var _ http.ResponseWriter = (*Attempt)(nil)

// NewAttempt returns the writer for one model's answer. Before are the
// models that declined already, in their order.
func NewAttempt(out http.ResponseWriter, model string, stream bool, before []Refusal) *Attempt {
	return &Attempt{out: out, model: model, stream: stream, before: before, header: http.Header{}}
}

// Header implements http.ResponseWriter.
func (attempt *Attempt) Header() http.Header {
	if attempt.passing {
		return attempt.out.Header()
	}

	return attempt.header
}

// WriteHeader implements http.ResponseWriter.
func (attempt *Attempt) WriteHeader(status int) {
	if attempt.status == 0 {
		attempt.status = status
	}
}

// Write implements http.ResponseWriter.
func (attempt *Attempt) Write(piece []byte) (int, error) {
	if attempt.status == 0 {
		attempt.status = http.StatusOK
	}

	if attempt.passing {
		return len(piece), attempt.pass(piece)
	}

	_, _ = attempt.held.Write(piece) // A buffer never fails.

	if attempt.stream && attempt.status == http.StatusOK {
		attempt.look()
	}

	return len(piece), nil
}

// FlushError lets http.ResponseController flush a stream that is let
// through. Nothing is flushed while the answer is held back.
func (attempt *Attempt) FlushError() error { //nolint:golint-sl,nolintlint // http.ResponseController looks for this signature.
	if !attempt.passing {
		return nil
	}

	return http.NewResponseController(attempt.out).Flush()
}

// look reads the events that arrived since the last call, until one says
// whether the model answers or declines.
func (attempt *Attempt) look() {
	for !attempt.passing && attempt.refusal == nil {
		rest := attempt.held.Bytes()[attempt.scanned:]

		end := bytes.Index(rest, []byte(eventEnd))
		if end < 0 {
			return
		}

		attempt.scanned += end + len(eventEnd)
		data := dataOf(rest[:end])

		switch gjson.GetBytes(data, "type").String() {
		case typeStart:
			attempt.spent.read(gjson.GetBytes(data, "message.usage"))
		case blockStart:
			attempt.release()
		case typeDelta:
			attempt.ended = true
			attempt.spent.read(gjson.GetBytes(data, "usage"))

			if gjson.GetBytes(data, "delta.stop_reason").String() != typeRefusal {
				attempt.release()

				return
			}

			attempt.refusal = &Refusal{Model: attempt.model, Category: gjson.GetBytes(data, "delta.stop_details.category").String(), spent: attempt.spent}
		}
	}
}

// dataOf returns the JSON of one event of a stream.
func dataOf(event []byte) []byte {
	for line := range bytes.SplitSeq(event, []byte("\n")) {
		if data, isData := bytes.CutPrefix(line, []byte("data:")); isData {
			return bytes.TrimSpace(data)
		}
	}

	return nil
}

// Finish says how the attempt ended, once the gateway is done with it. An
// answer that isn't a stream and is no refusal goes to the client here.
func (attempt *Attempt) Finish() Outcome {
	switch {
	case attempt.passing:
		return Answered
	case attempt.status != http.StatusOK:
		return Failed
	case attempt.refusal != nil:
		return Declined
	case attempt.stream:
		// A stream that ended without content and without a reason to
		// stop is an error event, or broke off.
		return Failed
	}

	body := attempt.held.Bytes()
	if gjson.GetBytes(body, "stop_reason").String() != typeRefusal {
		attempt.Release()

		return Answered
	}

	spent := usage{}
	spent.read(gjson.GetBytes(body, "usage"))
	attempt.refusal = &Refusal{Model: attempt.model, Category: gjson.GetBytes(body, "stop_details.category").String(), spent: spent}

	return Declined
}

// Refusal returns the refusal of an attempt that ended as Declined.
func (attempt *Attempt) Refusal() Refusal {
	if attempt.refusal == nil {
		return Refusal{Model: attempt.model}
	}

	return *attempt.refusal
}

// Release sends the client what the attempt held back: the last refusal
// when no model is left, or an error when there is nothing better.
func (attempt *Attempt) Release() {
	if attempt.passing {
		return
	}

	if attempt.status == 0 {
		attempt.status = http.StatusOK
	}

	if !attempt.stream && attempt.status == http.StatusOK && len(attempt.before) > 0 {
		merged := attempt.merged(attempt.held.Bytes())
		attempt.held.Reset()
		_, _ = attempt.held.Write(merged)
	}

	attempt.release()
}

// release lets the answer through from here on.
func (attempt *Attempt) release() {
	attempt.passing = true

	header := attempt.out.Header()
	maps.Copy(header, attempt.header)

	// The answer of a later model has other bytes than the provider sent.
	if len(attempt.before) > 0 {
		header.Del("Content-Length")
	}

	attempt.out.WriteHeader(attempt.status)

	held := attempt.held.Bytes()
	attempt.held = bytes.Buffer{}

	if len(held) > 0 {
		_ = attempt.pass(held) // The client is gone when this fails.
	}
}

// pass sends bytes to the client. The first model's answer goes as it
// came. A later model's stream gets the handovers on its way.
func (attempt *Attempt) pass(piece []byte) error {
	if len(attempt.before) == 0 || !attempt.stream || attempt.status != http.StatusOK {
		_, writeErr := attempt.out.Write(piece)

		return writeErr
	}

	return attempt.rewrite(piece)
}
