package endpoint

import (
	"bytes"
	"io"
	"net/http"

	"go.uber.org/zap"

	"github.com/spechtlabs/ai-gateway/pkg/gateway/execute"
	"github.com/spechtlabs/ai-gateway/pkg/gateway/fallback"
	"github.com/spechtlabs/ai-gateway/pkg/id"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// fallbackIDHeader names the request IDs of the further models that were
// asked, in their order. Each attempt is a request of its own in the usage.
const fallbackIDHeader = "X-Aigw-Fallback-Request-Id"

// fallBack runs a request that lists models for the case that the first
// one declines. Anthropic's API asks them itself. Where another upstream
// answered with a refusal, the gateway asks the next model of the list, as
// a request of its own: it passes the same rules, budgets and routes as
// one the client sent, and is billed at its own model's price.
//
// The answer is held back until the model said something, so the client
// never sees a refusal that a later model answers.
func (handler *Handler) fallBack(writer http.ResponseWriter, request *http.Request, job *execute.Job, plan fallback.Plan, denied *state.Denial) {
	ctx := request.Context()

	// The executor gives the body back while the first model answers. A
	// gateway without room for a second copy passes the refusal on.
	size := int64(len(job.Request.Body.Source()))
	if !handler.bodies.memory.TryAcquire(size) {
		handler.run(ctx, writer, job, denied)

		return
	}
	defer handler.bodies.memory.Release(size)

	original := bytes.Clone(job.Request.Body.Source())
	codec, operation := job.Codec, job.Operation

	attempt := fallback.NewAttempt(writer, plan.Model, plan.Stream, nil)
	handler.run(ctx, attempt, job, denied)

	var (
		refused []fallback.Refusal
		held    *fallback.Attempt
	)

	outcome := attempt.Finish()

	// After the first attempt the list is the gateway's: a later request
	// has none, so no upstream runs it.
	for index := 0; outcome == fallback.Declined && (index > 0 || job.FallbackLeft) && index < len(plan.Entries) && ctx.Err() == nil; index++ {
		held = attempt
		refused = append(refused, attempt.Refusal())

		next, nextDenied := handler.again(writer, request, codec, operation, plan.Body(original, index))
		if next == nil {
			outcome = fallback.Failed

			break
		}

		next.ReceivedAt = handler.clock()
		writer.Header().Add(fallbackIDHeader, next.RequestID)
		handler.logger.Ctx(ctx).Info("model declined, asking the next one", zap.String("request_id", job.RequestID), zap.String("next_request_id", next.RequestID),
			zap.String("declined", refused[index].Model), zap.String("category", refused[index].Category), zap.String("next", plan.Entries[index].Model))

		attempt = fallback.NewAttempt(writer, plan.Entries[index].Model, plan.Stream, refused)
		handler.run(ctx, attempt, next, nextDenied)
		outcome = attempt.Finish()
	}

	switch {
	case outcome == fallback.Answered:
	case outcome == fallback.Failed && held != nil:
		// A model that can't be asked is no answer: the client gets the
		// refusal it would have got without the list.
		held.Release()
	default:
		attempt.Release()
	}
}

// again prepares the request for another model, the way a request of a
// client is prepared. It returns no job when that model can't be asked,
// which is written down like every refused request.
func (handler *Handler) again(writer http.ResponseWriter, request *http.Request, codec protocol.Codec, operation protocol.Operation, body []byte) (*execute.Job, *state.Denial) {
	ctx := request.Context()

	another := request.Clone(ctx)
	another.Body, another.ContentLength = io.NopCloser(bytes.NewReader(body)), int64(len(body))

	denied := &state.Denial{RequestID: id.New(), At: handler.clock(), Endpoint: request.URL.Path}

	job, failure := handler.prepare(writer, another, codec, operation, denied)
	if failure != nil {
		handler.deny(ctx, denied, failure.Status, failure.ErrorCode(), state.Reason{})
		handler.logger.Ctx(ctx).Info("fallback model not asked", zap.String("request_id", denied.RequestID), zap.Int("status", failure.Status), zap.Error(failure.Problem))

		return nil, denied
	}

	return job, denied
}
