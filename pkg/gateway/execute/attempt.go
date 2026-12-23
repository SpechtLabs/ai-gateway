package execute

import (
	"context"
	"net/http"
	"slices"
	"time"

	"go.uber.org/zap"

	"github.com/spechtlabs/ai-gateway/pkg/gateway/decide"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/provider"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

const (
	// retryDelay is the pause before another attempt at the same upstream.
	retryDelay = 300 * time.Millisecond

	// maxRetryDelay is the longest pause a provider can ask for. With a
	// longer one, another upstream is faster.
	maxRetryDelay = 2 * time.Second
)

// call asks one upstream after the other until one answers.
func (executor *Executor) call(ctx context.Context, writer http.ResponseWriter, run *run, started state.Started) {
	// The call outlives the client for a while, to learn the real usage.
	callCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	defer cancel()

	stop := context.AfterFunc(ctx, func() {
		timer := time.AfterFunc(executor.linger, cancel)
		context.AfterFunc(callCtx, func() { timer.Stop() })
	})
	defer stop()

	var tried []string

	current := run.candidate(started.Candidate)
	executor.enter(run, current)
	run.tracing.chose(started, current, "")

	for {
		result := executor.persist(callCtx, ctx, run, current)

		switch {
		case result.response != nil:
			executor.answer(callCtx, ctx, writer, run, current, result)

			return
		case ctx.Err() != nil:
			run.event.Status = statusClientGone
			run.tracing.then(state.ReasonClientLeft, outcome{})

			// A call the gateway ended itself because the client left is
			// no failure of the provider. One that failed before stays.
			if callCtx.Err() != nil {
				run.retag("")
			}

			return
		case result.final || (result.kind != "" && current.Target.NoFailover):
			run.tracing.then(stopped(result), result)
			executor.giveUp(ctx, writer, run, result)

			return
		}

		tried = append(tried, current.Target.Upstream)

		next, found := executor.next(ctx, run, tried, result)
		if !found {
			run.tracing.then(state.ReasonStoppedNowhere, result)
			executor.giveUp(ctx, writer, run, result)

			return
		}

		if result.complaint != "" {
			run.tracing.then(state.ReasonMovedRefused, result)
		} else {
			run.tracing.then(state.ReasonMoved, result)
		}

		executor.metrics.Failover(ctx, current.Target.Upstream, next.Target.Upstream, result.reason())

		current = next
		executor.enter(run, current)
	}
}

// stopped names why a failure ended the request where another upstream was
// left.
func stopped(failed outcome) state.ReasonCode {
	if failed.final {
		return state.ReasonStoppedFinal
	}

	return state.ReasonStoppedNoFailover
}

// persist calls one upstream until it answers, the client leaves, or
// another try isn't worth it.
func (executor *Executor) persist(callCtx, client context.Context, run *run, candidate decide.Candidate) outcome {
	retried := map[state.FailureKind]int64{}

	for {
		result := executor.attempt(callCtx, run, candidate)
		if result.response != nil || client.Err() != nil {
			return result
		}

		if result.again {
			run.tracing.then(result.why, result)

			continue
		}

		if result.kind != "" {
			executor.report(client, run, candidate, result)
		}

		if result.final || candidate.Target.NoFailover || retried[result.kind] >= executor.retries(result.kind) || !pause(client, result) {
			return result
		}

		retried[result.kind]++

		run.tracing.then(state.ReasonRetry, result)
	}
}

// enter notes what the upstream keeps. Its name follows when it is called.
func (*Executor) enter(run *run, candidate decide.Candidate) {
	run.event.Retention, run.event.Proof = candidate.Clearance.Level(), candidate.Clearance.Source()
	run.healthy, run.quotaTokens = false, 0
	run.plain = false
	run.refused, run.tested = nil, nil
	run.prices = newPrices(run.job, candidate)
}

// next picks another upstream.
func (executor *Executor) next(ctx context.Context, run *run, tried []string, failed outcome) (decide.Candidate, bool) {
	if len(tried) >= len(run.job.Decision.Candidates) {
		return decide.Candidate{}, false
	}

	started, nextErr := executor.store.Next(ctx, run.start, tried)
	if nextErr != nil || started.Verdict != state.VerdictOK {
		return decide.Candidate{}, false
	}

	next := run.candidate(started.Candidate)
	run.tracing.chose(started, next, tried[len(tried)-1])

	executor.logger.Ctx(ctx).Warn("request moves to another upstream", zap.String("request_id", run.job.RequestID),
		zap.String("from", tried[len(tried)-1]), zap.String("to", next.Target.Upstream), zap.String("reason", failed.reason()))

	return next, true
}

// report records a failure, which can take the upstream out.
func (executor *Executor) report(ctx context.Context, run *run, candidate decide.Candidate, failed outcome) {
	target := candidate.Target

	executor.metrics.UpstreamError(ctx, target.Upstream, string(failed.kind))
	executor.logger.Ctx(ctx).Warn("upstream failed", zap.String("request_id", run.job.RequestID), zap.String("upstream", target.Upstream),
		zap.String("model_id", target.ModelID), zap.String("kind", string(failed.kind)), zap.Int("status", failed.status),
		zap.String("upstream_request_id", failed.requestID), zap.NamedError("cause", rootCause(failed.err)))

	// An upstream without failover fails fast and has nowhere else to send
	// its requests, so a pause would only turn the provider's own answer
	// into the gateway's. Its failures are recorded and never counted.
	openAfter := pick(executor.failover.OpenAfter, failed.kind)
	if target.NoFailover {
		openAfter = 0
	}

	// Counting tokens is another API than generating, on Bedrock even at
	// another endpoint with its own model IDs and permissions. A count that
	// fails says nothing about whether the model answers, and must not
	// take it out for the requests that matter.
	if run.job.Operation == protocol.OperationCountTokens {
		openAfter = 0
	}

	failErr := executor.store.Fail(ctx, state.Failure{
		Upstream: target.Upstream, ModelID: target.ModelID, Kind: failed.kind,
		Model: run.event.Model, Status: failed.status, Message: said(failed), RequestID: run.job.RequestID,
		OpenAfter: openAfter, OpenFor: executor.failover.OpenFor,
		LowerQuota: failed.kind == state.FailureRateLimit && target.Quota != nil,
	})
	if failErr != nil {
		executor.logger.Ctx(ctx).Warn("an upstream's failure could not be counted", zap.Error(failErr))
	}
}

func (executor *Executor) retries(kind state.FailureKind) int64 {
	return pick(executor.failover.Retries, kind)
}

// pause waits before a retry. It returns false when the provider asks for
// more patience than it is worth.
func pause(ctx context.Context, failed outcome) bool {
	delay := max(retryDelay, failed.retryAfter)
	if delay > maxRetryDelay {
		return false
	}

	select {
	case <-ctx.Done():
		return false
	case <-time.After(delay):
		return true
	}
}

// attempt calls one upstream once.
func (executor *Executor) attempt(ctx context.Context, run *run, candidate decide.Candidate) outcome {
	prepared, failed := executor.prepare(run, candidate)
	if failed != nil {
		return *failed
	}

	if !run.called {
		run.called = true

		executor.metrics.Overhead(ctx, executor.clock().Sub(run.job.ReceivedAt))
	}

	// From here on a provider was reached, and the event says which.
	run.event.Attempts++
	run.event.Upstream, run.event.ModelID = candidate.Target.Upstream, candidate.Target.ModelID

	if run.recording != nil {
		run.recording.Sent(prepared.body)
	}

	if run.job.Sent != nil {
		run.job.Sent(candidate.Format, prepared.body)
	}

	began := executor.clock()
	run.tracing.began = began
	result := executor.ask(ctx, run, candidate, prepared)
	run.note(candidate, result, executor.clock().Sub(began))

	return result
}

// ask sends the prepared request and classifies what comes back.
func (executor *Executor) ask(ctx context.Context, run *run, candidate decide.Candidate, prepared prepared) outcome {
	response, callErr := executor.providers[candidate.Target.Upstream].Call(ctx, executor.newCall(run, candidate, prepared.body))
	if callErr != nil {
		return unanswered(ctx, callErr)
	}

	if response.Status < http.StatusBadRequest {
		if run.plain {
			executor.lessons.learn(lesson(candidate, run.unsure), executor.clock())
		}

		// Only an answer proves that the parameter was all that was wrong.
		for _, name := range run.tested {
			executor.paramLessons.learn(candidate, name, executor.clock())
		}

		return executor.checkStart(run, prepared, response)
	}

	failure := rejected(response, executor.clock())
	if failure.unreadable && !run.everything && executor.converter != nil {
		executor.metrics.Rejected(ctx, candidate.Target.Upstream)
		executor.logger.Ctx(ctx).Error("upstream refused encrypted content that should have been readable, converting all of it",
			zap.String("request_id", run.job.RequestID), zap.String("upstream", candidate.Target.Upstream))

		run.everything = true

		return outcome{again: true, why: state.ReasonReconvert, status: failure.status, requestID: failure.requestID}
	}

	failure.prepared = prepared

	if name := refusedParam(candidate, failure.status, failure.body); failure.final && name != "" && len(run.tested) < maxRefusedParams && !slices.Contains(run.refused, name) {
		run.refused, run.tested = append(run.refused, name), append(run.tested, name)

		return outcome{again: true, why: state.ReasonSimplified, complaint: "the parameter `" + name + "`", status: failure.status, requestID: failure.requestID}
	}

	if refused := complaint(candidate, failure.status, failure.body); failure.final && refused != "" {
		if run.unsure != "" && !run.plain {
			run.plain = true

			return outcome{again: true, why: state.ReasonSimplified, complaint: refused, status: failure.status, requestID: failure.requestID}
		}

		failure.complaint, failure.final = refused, candidate.Target.NoFailover
	}

	return failure
}

func (*Executor) newCall(run *run, candidate decide.Candidate, body []byte) provider.Call {
	return provider.Call{
		Clearance: candidate.Clearance, Format: candidate.Format, Operation: run.job.Operation, ModelID: candidate.Target.ModelID,
		Endpoint: candidate.Target.Endpoint, Stream: run.job.Request.Stream, ZeroRetention: run.job.Decision.ZeroRetention,
		Body: body, Header: run.header(),
	}
}

// origins returns the upstreams that can read the encrypted parts of the
// request, the most recent first.
func (executor *Executor) origins(job *Job) []string {
	if executor.converter == nil {
		return nil
	}

	var upstreams []string

	for _, origin := range slices.Backward(executor.converter.Origins(job.Request.Body.Source(), job.Principal.ID)) {
		for _, candidate := range job.Decision.Candidates {
			if name := candidate.Target.Upstream; origin.Readable(candidate.Target.Origin) && !slices.Contains(upstreams, name) {
				upstreams = append(upstreams, name)
			}
		}
	}

	return upstreams
}
