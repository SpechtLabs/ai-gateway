package execute

import (
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// denied says why the shared state let a request not start, with the
// numbers the answer was decided on.
func (run *run) denied(started state.Started, failure *protocol.Failure) *state.Trace {
	trace := &state.Trace{Renamed: run.job.Renamed, Allowed: run.job.Decision.Allowed, Routed: run.job.Decision.Routed}

	switch failure.Code {
	case protocol.CodeBlocked:
		trace.Refused = state.Reason{Code: state.ReasonRefusedBlocked}
	case protocol.CodeBudget, protocol.CodeBudgetModel:
		trace.Refused = state.Reason{Code: state.ReasonRefusedBudget}
		if failure.Code == protocol.CodeBudgetModel {
			trace.Refused.Code = state.ReasonRefusedBudgetModel
		}

		if started.Exhausted < len(started.Budgets) {
			used := started.Budgets[started.Exhausted]
			trace.Refused.Name, trace.Refused.Used, trace.Refused.Limit = used.Name, int64(used.Spent), int64(used.Limit)
		}
	case protocol.CodeConcurrency:
		trace.Refused = state.Reason{Code: state.ReasonRefusedBusy}
	case protocol.CodeQuotaFull:
		trace.Refused = state.Reason{Code: state.ReasonRefusedQuota}

		// Each upstream says how full it was.
		for _, candidate := range run.job.Decision.Candidates {
			if why, told := started.Why[candidate.Target.Upstream]; told && len(trace.Candidates) < state.MaxTraceCandidates {
				trace.Candidates = append(trace.Candidates, state.TraceCandidate{
					Upstream: candidate.Target.Upstream, ModelID: candidate.Target.ModelID, Outcome: state.OutcomeSkipped, Reason: why,
				})
			}
		}
	default:
		trace.Refused = state.Reason{Code: state.ReasonRefusedOther, Name: string(failure.Code)}
	}

	return trace
}
