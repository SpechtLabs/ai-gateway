package adminapi

import (
	"context"
	"errors"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/state"
	"github.com/spechtlabs/ai-gateway/pkg/store"
)

// decision answers why a request went where it went. Whoever may see the
// request may see this: its owner, and everybody who sees all usage.
func (handler *Handler) decision(ctx context.Context, request call) (reply, humane.Error) {
	found, readErr := handler.store.Decision(ctx, request.PathValue("id"))
	if _, isMissing := errors.AsType[*store.NotFoundError](readErr); isMissing {
		// No event: the gateway may have refused it before it started.
		return handler.denial(ctx, request)
	}

	if readErr != nil {
		return nil, readErr
	}

	// Somebody else's request doesn't exist for this person.
	if !request.seesAll() && found.User != request.principal.ID {
		return nil, store.NotFound("There is no such request.", "Check the request ID. You can open your own requests only.")
	}

	return newDecision(found), nil
}

// denial answers why a request was refused before it started.
func (handler *Handler) denial(ctx context.Context, request call) (reply, humane.Error) {
	denied, readErr := handler.store.Denial(ctx, request.PathValue("id"))
	if readErr != nil {
		return nil, readErr
	}

	if !request.seesAll() && denied.User != request.principal.ID {
		return nil, store.NotFound("There is no such request.", "Check the request ID. You can open your own requests only.")
	}

	decision := newDecision(store.Decision{RequestedModel: denied.RequestedModel, Model: denied.Model, Trace: &denied.Trace})
	decision.Status, decision.Error = denied.Status, denied.Error

	return decision, nil
}

func newDecision(found store.Decision) v1alpha1.Decision {
	decision := v1alpha1.Decision{
		RequestedModel: found.RequestedModel, Model: found.Model,
		Candidates: []v1alpha1.DecisionCandidate{}, Attempts: []v1alpha1.DecisionAttempt{},
	}

	if found.Trace == nil {
		// What the event itself knows about the calls.
		for _, tried := range found.Tried {
			decision.Attempts = append(decision.Attempts, v1alpha1.DecisionAttempt{
				Upstream: tried.Upstream, Status: tried.Status, Error: string(tried.Kind), DurationMillis: tried.Millis,
			})
		}

		// An event of an older gateway counted its calls and listed none.
		// What it says about its last one is better than an answered
		// request that seems to have called nobody.
		if last := found.Last; len(found.Tried) == 0 && found.Calls > 0 && last.Upstream != "" {
			decision.Attempts = append(decision.Attempts, v1alpha1.DecisionAttempt{
				Upstream: last.Upstream, ModelID: last.ModelID, Status: last.Status, FirstByteMillis: last.FirstByteMillis,
				DurationMillis: last.DurationMillis, ProviderRequestID: last.RequestID,
			})
		}

		return decision
	}

	trace := found.Trace
	decision.Renamed, decision.Allowed, decision.Routed = reasonOf(trace.Renamed), reasonOf(trace.Allowed), reasonOf(trace.Routed)

	for _, candidate := range trace.Candidates {
		decision.Candidates = append(decision.Candidates, v1alpha1.DecisionCandidate{
			Upstream: candidate.Upstream, RunsAs: candidate.ModelID, Outcome: string(candidate.Outcome), Reason: reasonOf(candidate.Reason),
		})
	}

	for _, attempt := range trace.Calls {
		decision.Attempts = append(decision.Attempts, v1alpha1.DecisionAttempt{
			Upstream: attempt.Upstream, ModelID: attempt.ModelID, Endpoint: attempt.Endpoint, Format: attempt.Format,
			Status: attempt.Status, Error: string(attempt.Error), FirstByteMillis: attempt.FirstByteMillis,
			DurationMillis: attempt.DurationMillis, ProviderRequestID: attempt.RequestID, Next: reasonOf(attempt.Next),
		})
	}

	for _, change := range trace.Changes {
		decision.Changes = append(decision.Changes, *reasonOf(change))
	}

	decision.ZeroRetention = trace.ZeroRetention

	if trace.Refused.Code != "" {
		decision.Refused = reasonOf(trace.Refused)
	}

	for _, budget := range trace.Budgets {
		decision.Budgets = append(decision.Budgets, v1alpha1.DecisionBudget{Name: budget.Name, ReservedMicros: budget.Reserved, SettledMicros: budget.Settled})
	}

	return decision
}

// reasonOf writes a reason for people. It is nil where there is none.
func reasonOf(reason state.Reason) *v1alpha1.DecisionReason {
	if reason.Code == "" {
		return nil
	}

	return &v1alpha1.DecisionReason{Code: string(reason.Code), Sentence: reason.Sentence()}
}
