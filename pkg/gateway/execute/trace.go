package execute

import (
	"strings"
	"time"

	"github.com/spechtlabs/ai-gateway/pkg/gateway/decide"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/protocol/scan"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// betaPrefix is how a beta that was left out is named among the dropped
// parameters.
const betaPrefix = "anthropic-beta."

// tracing collects why a request went where it went. Its lists begin in the
// arrays here, which are part of the run: a request that takes the first
// upstream and gets its answer needs no memory of its own for the trace.
type tracing struct {
	trace state.Trace

	candidates [4]state.TraceCandidate
	calls      [2]state.TraceCall
	changes    [4]state.Reason
	budgets    [3]state.TraceBudget

	// began is when the last call started.
	began time.Time
}

// open lists the upstreams of the model in the order of the route, the
// ones that were ruled out before the request started among them.
func (tracing *tracing) open(job *Job) {
	decision := &job.Decision
	tracing.trace.Renamed, tracing.trace.Allowed, tracing.trace.Routed = job.Renamed, decision.Allowed, decision.Routed
	tracing.trace.ZeroRetention = decision.ZeroRetention
	tracing.trace.Candidates = tracing.candidates[:0]
	tracing.trace.Calls, tracing.trace.Changes, tracing.trace.Budgets = tracing.calls[:0], tracing.changes[:0], tracing.budgets[:0]

	dropped, kept := 0, 0

	for position := 0; position < len(decision.Candidates)+len(decision.Dropped) && position < state.MaxTraceCandidates; position++ {
		if dropped < len(decision.Dropped) && (decision.Dropped[dropped].Position == position || kept == len(decision.Candidates)) {
			drop := decision.Dropped[dropped]
			dropped++

			tracing.trace.Candidates = append(tracing.trace.Candidates, state.TraceCandidate{Upstream: drop.Upstream, Outcome: state.OutcomeSkipped, Reason: drop.Why})

			continue
		}

		target := decision.Candidates[kept].Target
		kept++

		tracing.trace.Candidates = append(tracing.trace.Candidates, state.TraceCandidate{
			Upstream: target.Upstream, ModelID: target.ModelID, Outcome: state.OutcomeUnused, Reason: state.Reason{Code: state.ReasonNotNeeded},
		})
	}
}

// at returns the entry of an upstream that wasn't ruled out by the decision.
func (tracing *tracing) at(upstream string) *state.TraceCandidate {
	for index := range tracing.trace.Candidates {
		if entry := &tracing.trace.Candidates[index]; entry.Upstream == upstream && entry.ModelID != "" {
			return entry
		}
	}

	return nil
}

// chose notes what the shared state said about its choice. from names the
// upstream the request left, after a failure.
func (tracing *tracing) chose(started state.Started, chosen decide.Candidate, from string) {
	if started.Degraded {
		tracing.changed(state.Reason{Code: state.ReasonDegraded})
	}

	for upstream, why := range started.Why {
		if entry := tracing.at(upstream); entry != nil && entry.Outcome != state.OutcomeCalled {
			entry.Outcome, entry.Reason = state.OutcomeSkipped, why
		}
	}

	entry := tracing.at(chosen.Target.Upstream)
	if entry == nil {
		return
	}

	entry.Outcome, entry.Reason = state.OutcomeCalled, tracing.why(started, chosen, from)

	// An upstream before the chosen one that nothing ruled out was passed
	// over for the session's own.
	if code := entry.Reason.Code; code != state.ReasonSession && code != state.ReasonOrigin {
		return
	}

	for index := range tracing.trace.Candidates {
		other := &tracing.trace.Candidates[index]
		if other == entry {
			return
		}

		if other.Outcome == state.OutcomeUnused {
			other.Reason = state.Reason{Code: state.ReasonSessionElsewhere, Name: chosen.Target.Upstream}
		}
	}
}

// why says what made the shared state choose this upstream.
func (tracing *tracing) why(started state.Started, chosen decide.Candidate, from string) state.Reason {
	upstream := chosen.Target.Upstream

	switch {
	case started.LastResort:
		return state.Reason{Code: state.ReasonLastResort}
	case from != "":
		return state.Reason{Code: state.ReasonFailover, Name: from}
	case upstream == started.Reads:
		return state.Reason{Code: state.ReasonOrigin}
	case upstream == started.Home:
		return state.Reason{Code: state.ReasonSession}
	}

	code := state.ReasonFirst

	for _, other := range tracing.trace.Candidates {
		if other.Upstream == upstream {
			break
		}

		if other.Outcome != state.OutcomeSkipped {
			continue
		}

		if other.Reason.Code == state.ReasonQuota {
			return state.Reason{Code: state.ReasonOverflow}
		}

		code = state.ReasonNextInOrder
	}

	return state.Reason{Code: code}
}

// changed notes something the gateway did to the request or the answer,
// once, however many calls it is done for.
func (tracing *tracing) changed(reason state.Reason) {
	for _, known := range tracing.trace.Changes {
		if known.Code == reason.Code && known.Name == reason.Name {
			return
		}
	}

	if len(tracing.trace.Changes) < state.MaxTraceChanges {
		tracing.trace.Changes = append(tracing.trace.Changes, reason)
	}
}

// called adds a call to a provider.
func (tracing *tracing) called(candidate decide.Candidate, result outcome, status int, took time.Duration) {
	if len(tracing.trace.Calls) >= state.MaxTried {
		return
	}

	call := state.TraceCall{
		Upstream: candidate.Target.Upstream, ModelID: candidate.Target.ModelID, Endpoint: candidate.Target.Endpoint, Format: string(candidate.Format),
		Status: status, Error: result.kind, DurationMillis: took.Milliseconds(), RequestID: result.requestID,
	}

	if result.response != nil {
		call.FirstByteMillis = took.Milliseconds()
	}

	tracing.trace.Calls = append(tracing.trace.Calls, call)
}

// then says why another call followed the last one, or why none did.
func (tracing *tracing) then(code state.ReasonCode, failed outcome) {
	last := len(tracing.trace.Calls) - 1
	if last < 0 {
		return
	}

	tracing.trace.Calls[last].Next = state.Reason{Code: code, Name: failed.complaint, Detail: string(failed.kind)}
}

// endCall completes the last call with what only the end of the request
// knows.
func (tracing *tracing) endCall(event *state.Event, now time.Time) {
	last := len(tracing.trace.Calls) - 1
	if last < 0 || last != event.Attempts-1 || last >= len(event.Tried) {
		return
	}

	call := &tracing.trace.Calls[last]
	// The kind of the last call can change after it was noted.
	call.Error = event.Tried[last].Kind

	if call.FirstByteMillis > 0 {
		call.DurationMillis = now.Sub(tracing.began).Milliseconds()
	}

	if call.RequestID == "" {
		call.RequestID = event.UpstreamRequestID
	}
}

// dropped notes the parameters and the betas that were left out.
func (tracing *tracing) dropped(names []string) {
	var (
		betas  []string
		header bool
	)

	for _, name := range names {
		beta, isBeta := strings.CutPrefix(name, betaPrefix)

		switch {
		case isBeta:
			betas = append(betas, beta)
		case name == droppedBetaHeader:
			// The whole header stayed behind, because another format has
			// other features and none of these names.
			header = true
		default:
			tracing.changed(state.Reason{Code: state.ReasonParameterDropped, Name: name})
		}
	}

	if len(betas) > 0 || header {
		tracing.changed(state.Reason{Code: state.ReasonBetasDropped, Name: strings.Join(betas, ", ")})
	}
}

// closeTrace completes the trace with what is known when the request ends.
func (run *run) closeTrace(now time.Time) {
	tracing, event := &run.tracing, &run.event

	tracing.endCall(event, now)
	tracing.dropped(event.Dropped)

	switch {
	case run.job.Operation == protocol.OperationSearch:
		tracing.changed(state.Reason{Code: state.ReasonSearchOnly, Number: int64(event.Searches)})
	case event.Searches > 0:
		tracing.changed(state.Reason{Code: state.ReasonSearch, Number: int64(event.Searches)})
	}

	if event.Converted > 0 {
		tracing.changed(state.Reason{Code: state.ReasonOpened, Number: int64(event.Converted)})
	}

	if run.redacted {
		tracing.changed(state.Reason{Code: state.ReasonRedacted})
	}

	for _, held := range run.start.Budgets {
		if len(tracing.trace.Budgets) == state.MaxTraceBudgets {
			break
		}

		tracing.trace.Budgets = append(tracing.trace.Budgets, state.TraceBudget{Name: held.Name, Reserved: int64(run.start.Estimate), Settled: int64(event.Cost)})
	}

	event.Trace = &tracing.trace
}

// cached notes that cache points were added, and returns them.
func (run *run) cached(points []scan.Change) []scan.Change {
	if len(points) > 0 {
		run.tracing.changed(state.Reason{Code: state.ReasonCachePoints})
	}

	return points
}

// translated notes a request that goes out in another format.
func (tracing *tracing) translated(from, to protocol.Format, limit int64) {
	tracing.changed(state.Reason{Code: state.ReasonTranslated, Name: string(from), Detail: string(to)})

	if limit > 0 {
		tracing.changed(state.Reason{Code: state.ReasonMaxOutput, Number: limit})
	}
}
