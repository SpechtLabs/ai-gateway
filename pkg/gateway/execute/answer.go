package execute

import (
	"context"
	"errors"
	"io"
	"maps"
	"net/http"
	"strconv"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"go.uber.org/zap"

	"github.com/spechtlabs/ai-gateway/pkg/gateway/decide"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/protocol/codecs"
	"github.com/spechtlabs/ai-gateway/pkg/provider"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

const (
	// streamBuffer is the most that is passed on at once. Reads return
	// earlier, as soon as the provider sent something.
	streamBuffer = 32 << 10

	// maxWhole bounds an answer that is not a stream.
	maxWhole = 64 << 20
)

// answer passes the provider's response on and counts its tokens. The client
// may leave earlier than the call ends, hence the two contexts.
func (executor *Executor) answer(ctx, client context.Context, writer http.ResponseWriter, run *run, candidate decide.Candidate, good outcome) {
	run.healthy = true
	run.event.Status = good.response.Status
	run.event.UpstreamRequestID = upstreamRequestID(good.response.Header)
	run.event.FirstByteMillis = executor.clock().Sub(run.job.ReceivedAt).Milliseconds()

	untranslated := func() {
		executor.refuse(client, writer, run, protocol.Failure{Status: http.StatusBadGateway, Code: protocol.CodeAnswerUntranslated, Problem: humane.New("The answer could not be translated.", "Report this as a bug.")})
	}

	response, interceptErr := executor.intercept(ctx, run, candidate, good)
	if interceptErr != nil {
		_ = good.response.Body.Close()

		untranslated()

		return
	}

	// After a search, the answer is in the client's format already.
	format := candidate.Format
	if good.prepared.searching {
		format, good.prepared.translated = run.job.Request.Format, false
	}

	meter := codecs.For(format).NewMeter()

	defer func() { _ = response.Body.Close() }()

	if run.recording != nil {
		run.recording.Response(response.Status, response.Header.Get("Content-Type"))
	}

	stages, stagesErr := executor.stages(run, candidate, good.prepared, executor.newSummary(ctx, run, candidate, good.prepared))
	if stagesErr != nil {
		untranslated()

		return
	}

	// Nothing is sent again after this point, and open streams would
	// otherwise hold their conversation for minutes.
	size := len(run.body)
	run.free()

	passing := &passing{executor: executor, client: client, writer: writer, run: run, response: response, meter: meter, stages: stages}

	var copyErr error
	if strings.HasPrefix(response.Header.Get("Content-Type"), "text/event-stream") {
		copyErr = passing.stream()
	} else {
		copyErr = passing.whole()
	}

	if copyErr != nil {
		executor.logger.Ctx(client).Warn("response broke off", zap.String("request_id", run.job.RequestID), zap.String("upstream", run.event.Upstream),
			zap.Bool("client_gone", client.Err() != nil), zap.String("reported", meter.Failed()), zap.NamedError("cause", rootCause(copyErr)))
	}

	// A turn with web searches works in the background, and may still do so
	// when its answer was cut short. Closing waits for its end, so that the
	// meters and the number of calls stand still before they are read.
	_ = response.Body.Close()

	executor.judge(ctx, run, meter.Failed(), copyErr != nil && client.Err() == nil)

	if len(run.metered) == 0 {
		run.charge(candidate, meter, size, client.Err() != nil)

		return
	}

	for _, single := range run.metered {
		run.charge(candidate, single, size, client.Err() != nil)
	}

	executor.chargeSearches(client, run, run.answered.Searches(), run.answered.Failures())
}

// judge records an answer that failed after it began. The client already
// has the status 200 then, so the provider's word inside the stream and a
// stream that ended early are all that tells it from a good one. A client
// that left on its own is no failure of the provider.
func (executor *Executor) judge(ctx context.Context, run *run, reported string, brokeOff bool) {
	if reported == "" && !brokeOff {
		return
	}

	kind := "stream_" + reported
	if reported == "" {
		kind = "stream_broke_off"
	}

	run.healthy = false
	run.event.Status, run.event.Error = http.StatusBadGateway, upstreamCode+kind
	run.retag(state.FailureStream)

	executor.metrics.UpstreamError(ctx, run.event.Upstream, kind)
}

// free gives up the conversation, unless a later step needs it.
func (run *run) free() {
	if run.compacts() || run.answered != nil {
		return
	}

	run.body, run.job.Request = nil, &protocol.Request{Format: run.job.Request.Format, Model: run.job.Request.Model, Stream: run.job.Request.Stream}
	run.job.Sent = nil // It holds the original body, and no provider is called again.
	run.job.Release()
}

// passing is an answer on its way to the client.
type passing struct {
	executor *Executor
	client   context.Context //nolint:containedctx // It lives as long as one answer.
	writer   http.ResponseWriter
	run      *run
	response *provider.Response
	meter    protocol.Meter
	stages   []stage
	gone     bool
}

// stream passes every piece on at once. When the client leaves, it reads on
// until the provider reports the usage or the call is canceled.
func (passing *passing) stream() error {
	passing.head()

	buffer := make([]byte, streamBuffer)

	for {
		count, readErr := passing.response.Body.Read(buffer)
		if count > 0 {
			passing.meter.Feed(buffer[:count])

			if passing.run.recording != nil {
				passing.run.recording.Write(buffer[:count])
			}

			passing.send(feed(passing.stages, buffer[:count]))
		}

		if readErr == nil {
			continue
		}

		_, complete := passing.meter.Usage()
		passing.send(finish(passing.stages))

		if errors.Is(readErr, io.EOF) && (complete || ended(passing.meter)) {
			return nil
		}

		// The provider's own error already tells the client what happened.
		if passing.meter.Failed() == "" {
			passing.breakOff()
		}

		return humane.Wrap(readErr, "The upstream's stream broke off.", "Check the provider's status page.")
	}
}

// ender is a meter of a format whose streams say when they are complete,
// apart from reporting the usage.
type ender interface {
	Ended() bool
}

// ended reports whether a stream without usage said that it is complete.
// Such an answer is whole, and nothing broke off.
func ended(meter protocol.Meter) bool {
	knows, isEnder := meter.(ender)

	return isEnder && knows.Ended() && meter.Failed() == ""
}

// breakOff ends the client's stream with an error, so that it tries again
// instead of taking half an answer for a whole one. A translated stream
// already ended with one.
func (passing *passing) breakOff() {
	if len(passing.stages) > 0 {
		if _, isSealing := passing.stages[0].(sealing); !isSealing {
			return
		}
	}

	passing.send(passing.run.job.Codec.StreamError(protocol.Failure{
		Status: http.StatusBadGateway, Code: protocol.CodeUpstreamBrokeOff, RequestID: passing.run.job.RequestID,
		Problem: humane.New("The provider's answer broke off.", "Try again."),
	}))
}

// send writes to the client as long as it is there.
func (passing *passing) send(chunk []byte) {
	if passing.gone || len(chunk) == 0 {
		return
	}

	if _, writeErr := passing.writer.Write(chunk); writeErr != nil {
		passing.gone = true

		return
	}

	if flushErr := http.NewResponseController(passing.writer).Flush(); flushErr != nil {
		passing.gone = true
	}
}

// whole passes a complete answer on.
func (passing *passing) whole() error {
	body, readErr := io.ReadAll(io.LimitReader(passing.response.Body, maxWhole))
	if readErr == nil {
		passing.meter.Whole(body)

		if passing.run.recording != nil {
			passing.run.recording.Write(body)
		}

		for _, current := range passing.stages {
			if body, readErr = current.Whole(body); readErr != nil {
				break
			}
		}
	}

	if readErr != nil {
		passing.run.event.Status = http.StatusBadGateway
		passing.run.job.Codec.WriteError(passing.writer, protocol.Failure{
			Status: http.StatusBadGateway, Code: protocol.CodeUpstreamBrokeOff, RequestID: passing.run.job.RequestID,
			Problem: humane.New("The provider's answer broke off.", "Try again."),
		})

		return humane.Wrap(readErr, "The upstream's answer broke off.", "Check the provider's status page.")
	}

	// With its length, the answer is complete for the client once it is
	// written, and not only when the request has been settled.
	passing.headers()
	passing.writer.Header().Set("Content-Length", strconv.Itoa(len(body)))
	passing.writer.WriteHeader(passing.response.Status)
	passing.send(body)

	return nil
}

func (passing *passing) head() {
	passing.headers()
	passing.writer.WriteHeader(passing.response.Status)
}

// headers takes over the provider's headers, except for the length: the
// answer may have been rewritten.
func (passing *passing) headers() {
	maps.Copy(passing.writer.Header(), passing.response.Header)
	passing.writer.Header().Del("Content-Length")
}
