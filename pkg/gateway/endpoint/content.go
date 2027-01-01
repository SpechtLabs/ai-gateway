package endpoint

import (
	"bytes"
	"net/http"
	"strings"

	"go.opentelemetry.io/otel/trace"

	"github.com/spechtlabs/ai-gateway/pkg/gateway/execute"
	"github.com/spechtlabs/ai-gateway/pkg/gateway/keep"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/telemetry/content"
	"github.com/spechtlabs/ai-gateway/pkg/translate"
	"github.com/spechtlabs/ai-gateway/pkg/translate/ir"
)

// maxCopied bounds the copy of an answer. A longer one isn't recorded,
// because a name that is cut in two wouldn't be found.
const maxCopied = 8 << 20

// tooLong stands in for an answer above maxCopied.
const tooLong = "[OMITTED: too long]"

// recordContent puts the prompt into the trace and returns the writer that
// the answer has to go through, and a function to call at the end. Without
// a recorder, and for models with zero data retention, nothing is copied.
func (handler *Handler) recordContent(span trace.Span, writer http.ResponseWriter, job *execute.Job) (answering http.ResponseWriter, finish func()) {
	if handler.content == nil || job.Decision.ZeroRetention || !span.IsRecording() {
		return writer, func() {}
	}

	_, short, _ := strings.Cut(job.Principal.ID, ":")
	person := content.Person{Names: []string{job.Principal.Name, short}}
	handler.content.Input(span, person, func() []byte { return job.Request.Body.Source() })

	// The same again in the structure of the GenAI conventions, for
	// backends that show a conversation. A body the translator can't read
	// is recorded above only.
	format := job.Request.Format
	handler.content.Conversation(span, person, func() *ir.Request {
		conversation, readErr := translate.ReadRequest(format, job.Request.Body.Source())
		if readErr != nil {
			return nil
		}

		return conversation
	})

	copied := &copyingWriter{ResponseWriter: writer}

	return copied, func() {
		handler.content.Output(span, person, copied.answer)
		handler.content.Answer(span, person, func() *ir.Answer {
			if copied.tooLong {
				return nil
			}

			answer, readErr := translate.ReadAnswer(format, copied.content.Bytes())
			if readErr != nil {
				return nil
			}

			return answer
		})
	}
}

// keep starts the stored copy of a request. A request under a rule of zero
// data retention is stored by nobody, the gateway included, and neither is
// a call that only counts tokens.
func (handler *Handler) keep(job *execute.Job) *keep.Record {
	if handler.keeper == nil || job.Decision.ZeroRetention || job.Operation == protocol.OperationCountTokens {
		return nil
	}

	_, short, _ := strings.Cut(job.Principal.ID, ":")
	original := job.Request.Body.Source()

	record := handler.keeper.Begin(keep.Request{
		ID: job.RequestID, ReceivedAt: job.ReceivedAt, User: job.Principal.ID, Names: []string{job.Principal.Name, short},
		Format: job.Request.Format, Body: original, Header: job.Header,
	})

	// The body is compared while it is still the request's: providers are
	// called before it is given back.
	job.Sent = func(format protocol.Format, body []byte) { record.Forwarded(format, body, original) }

	return record
}

// copyingWriter keeps a copy of the answer.
type copyingWriter struct {
	http.ResponseWriter

	content bytes.Buffer
	tooLong bool
}

// Write implements http.ResponseWriter.
func (copying *copyingWriter) Write(part []byte) (int, error) {
	if copying.tooLong = copying.tooLong || copying.content.Len()+len(part) > maxCopied; copying.tooLong {
		copying.content = bytes.Buffer{}
	} else {
		copying.content.Write(part)
	}

	return copying.ResponseWriter.Write(part) //nolint:wrapcheck // A decorator returns the error as it is.
}

// Unwrap lets http.ResponseController flush the stream.
func (copying *copyingWriter) Unwrap() http.ResponseWriter {
	return copying.ResponseWriter
}

func (copying *copyingWriter) answer() []byte {
	if copying.tooLong {
		return []byte(tooLong)
	}

	return copying.content.Bytes()
}
