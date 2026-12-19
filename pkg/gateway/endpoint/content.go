package endpoint

import (
	"bytes"
	"net/http"
	"strings"

	"go.opentelemetry.io/otel/trace"

	"github.com/spechtlabs/ai-gateway/pkg/gateway/execute"
	"github.com/spechtlabs/ai-gateway/pkg/telemetry/content"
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

	copied := &copyingWriter{ResponseWriter: writer}

	return copied, func() { handler.content.Output(span, person, copied.answer) }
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
