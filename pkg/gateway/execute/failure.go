package execute

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"go.uber.org/zap"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/envelope/convert"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/provider"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// upstreamCode starts the short code of every failure that a provider had
// a part in.
const upstreamCode = "upstream_"

// maxErrorBody bounds an error that is read before it is passed on.
const maxErrorBody = 1 << 20

// outcome is the result of one attempt. Exactly one of response, again,
// final and kind is set, or nothing if only this upstream can't serve the
// request.
type outcome struct {
	// response is a good answer.
	response *provider.Response
	prepared prepared

	// again asks for another attempt at the same upstream, and why says
	// what for.
	again bool
	why   state.ReasonCode

	// complaint is what the upstream refused that another one may take.
	complaint string

	// final means that other upstreams wouldn't answer differently.
	final bool

	// kind is set for failures that count against the upstream.
	kind state.FailureKind

	// failure replaces the provider's answer.
	failure *protocol.Failure

	// unreadable is set when the upstream couldn't read encrypted content.
	unreadable bool

	status      int
	contentType string
	body        []byte
	retryAfter  time.Duration
	requestID   string
	err         error
}

func (failed outcome) reason() string {
	if failed.kind == "" {
		return "unsuitable"
	}

	return string(failed.kind)
}

// unanswered classifies a call without a response.
func unanswered(ctx context.Context, callErr humane.Error) outcome {
	kind := state.FailureServer

	// The provider package cancels its own call when it takes too long.
	if ctx.Err() == nil && (errors.Is(callErr, context.Canceled) || errors.Is(callErr, context.DeadlineExceeded)) {
		kind = state.FailureTimeout
	}

	return outcome{kind: kind, err: callErr}
}

// rejected classifies an answer with an error status, and reads it.
func rejected(response *provider.Response) outcome {
	body, _ := io.ReadAll(io.LimitReader(response.Body, maxErrorBody))
	_ = response.Body.Close()

	failed := outcome{
		status: response.Status, body: body, contentType: response.Header.Get("Content-Type"), requestID: upstreamRequestID(response.Header),
		err: fmt.Errorf("status %d", response.Status), //nolint:err113 // Only for the log.
	}

	if seconds, parseErr := strconv.Atoi(response.Header.Get("Retry-After")); parseErr == nil {
		failed.retryAfter = time.Duration(seconds) * time.Second
	}

	switch {
	case response.Status == http.StatusTooManyRequests:
		failed.kind = state.FailureRateLimit
	case response.Status == http.StatusRequestTimeout:
		failed.kind = state.FailureTimeout
	case response.Status >= http.StatusInternalServerError:
		failed.kind = state.FailureServer
	case hidden(response.Status):
		failed.kind = state.FailureAuth
	default:
		failed.final = true
		failed.unreadable = convert.Refused(response.Status, body)
	}

	return failed
}

// hidden reports statuses that concern the gateway's own login or setup. A
// client would take a 401 for its own and sign out.
func hidden(status int) bool {
	return slices.Contains([]int{http.StatusUnauthorized, http.StatusPaymentRequired, http.StatusForbidden, http.StatusNotFound}, status) ||
		(status >= http.StatusMultipleChoices && status < http.StatusBadRequest)
}

func upstreamRequestID(header http.Header) string {
	for _, name := range []string{"Request-Id", "X-Request-Id", "X-Amzn-Requestid", "Apim-Request-Id", "X-Vercel-Id"} {
		if identifier := header.Get(name); identifier != "" {
			return identifier[:min(len(identifier), 128)]
		}
	}

	return ""
}

// checkStart looks at the first bytes of an answer. A provider that is
// overloaded can say so at the start of a stream, after a status of 200,
// and then it isn't too late for another upstream. An answer without any
// byte is no answer either, as a stream or whole: passing it on would give
// the client a 200 with nothing in it, and charge a guess for it.
func (*Executor) checkStart(run *run, prepared prepared, response *provider.Response) outcome {
	if hidden(response.Status) {
		return rejected(response)
	}

	first := make([]byte, streamBuffer)
	count, readErr := response.Body.Read(first)
	first = first[:count]

	refused := run.job.Request.Stream && bytes.HasPrefix(bytes.TrimSpace(first), []byte("event: error"))

	if refused || (readErr != nil && count == 0) {
		_ = response.Body.Close()

		return outcome{kind: state.FailureServer, status: response.Status, requestID: upstreamRequestID(response.Header), err: humane.New("The answer began with an error or was empty.", "Try again later.")}
	}

	response.Body = &resumed{Reader: io.MultiReader(bytes.NewReader(first), response.Body), Closer: response.Body}

	return outcome{response: response, prepared: prepared}
}

// resumed is a body whose first bytes were read already.
type resumed struct {
	io.Reader
	io.Closer
}

// giveUp tells the client about the last failure.
func (executor *Executor) giveUp(ctx context.Context, writer http.ResponseWriter, run *run, failed outcome) {
	run.event.UpstreamRequestID = failed.requestID

	if failed.failure != nil {
		executor.refuse(ctx, writer, run, *failed.failure)

		return
	}

	// The provider's own words are the most useful ones, unless they are
	// about the gateway's login.
	if failed.status >= http.StatusBadRequest && !hidden(failed.status) && len(failed.body) > 0 {
		run.event.Status, run.event.Error = failed.status, upstreamCode+strconv.Itoa(failed.status)
		executor.passError(writer, failed)

		return
	}

	failure := protocol.Failure{RequestID: run.job.RequestID, Status: http.StatusBadGateway, Code: protocol.CodeUpstreamFailed, Problem: humane.New(
		fmt.Sprintf("%q didn't answer.", run.job.Request.Model), "Try again in a few seconds.")}
	if failed.kind == state.FailureTimeout {
		failure.Status, failure.Code = http.StatusGatewayTimeout, protocol.CodeUpstreamTimeout
	}

	if failed.kind == state.FailureAuth {
		failure.Code = protocol.CodeUpstreamAuth
		failure.Problem = humane.New(fmt.Sprintf("The gateway could not use %q.", run.job.Request.Model), "Tell an administrator and give them the request ID.")
	}

	run.event.Status, run.event.Error = failure.Status, upstreamCode+string(failed.kind)
	if failed.kind == "" {
		// The provider refused the request and said nothing the client
		// could be shown.
		run.event.Error = upstreamCode + "unsuitable"
		if failed.status > 0 {
			run.event.Error = upstreamCode + strconv.Itoa(failed.status)
		}
	}
	run.job.Codec.WriteError(writer, failure)

	executor.logger.Ctx(ctx).Error("no upstream answered", zap.String("request_id", run.job.RequestID), zap.String("model", run.event.Model), zap.String("kind", string(failed.kind)))
}

// passError sends the provider's error in the client's format.
func (*Executor) passError(writer http.ResponseWriter, failed outcome) {
	protocol.SetRetry(writer.Header(), protocol.Failure{RetryAfter: failed.retryAfter, Code: protocol.CodeUpstreamError})

	body, contentType := failed.body, failed.contentType
	if failed.prepared.translated {
		body, contentType = failed.prepared.error(failed.status, body), "application/json"
	}

	writer.Header().Set("Content-Type", contentType)
	writer.WriteHeader(failed.status)

	_, _ = writer.Write(body) // The client is gone when this fails.
}

func errorCode(failure protocol.Failure) string {
	if failure.Budget {
		return "budget"
	}

	return "refused_" + strconv.Itoa(failure.Status)
}

func pick(counts config.FailureCounts, kind state.FailureKind) int64 {
	switch kind {
	case state.FailureRateLimit:
		return counts.RateLimit
	case state.FailureServer:
		return counts.ServerError
	case state.FailureTimeout:
		return counts.Timeout
	case state.FailureAuth:
		return counts.Auth
	default:
		return 0
	}
}

// rootCause returns the innermost error, which says what really happened.
func rootCause(err error) error {
	for {
		cause := errors.Unwrap(err)
		if cause == nil {
			return err
		}

		err = cause
	}
}
