package endpoint

import (
	"net/http"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"go.uber.org/zap"

	"github.com/spechtlabs/ai-gateway/pkg/gateway/decide"
	"github.com/spechtlabs/ai-gateway/pkg/gateway/execute"
	"github.com/spechtlabs/ai-gateway/pkg/identity/client"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// prepare does everything up to the decision.
func (handler *Handler) prepare(writer http.ResponseWriter, request *http.Request, codec protocol.Codec, operation protocol.Operation, denied *state.Denial) (*execute.Job, *protocol.Failure) {
	requestID := denied.RequestID

	principal, failure := handler.authenticate(request)
	denied.User = principal.ID

	if failure != nil {
		return nil, failure
	}

	body, release, status, bodyErr := handler.bodies.read(writer, request)
	if bodyErr != nil {
		return nil, &protocol.Failure{Status: status, Code: bodyCode(status), Problem: bodyErr}
	}

	parsed, parseErr := codec.Parse(body)
	if parseErr != nil {
		release()

		return nil, &protocol.Failure{Status: http.StatusBadRequest, Code: protocol.CodeInvalidRequest, Problem: parseErr}
	}

	job := &execute.Job{
		RequestID: requestID, Path: request.URL.Path, Operation: operation, Principal: principal, Client: client.Detect(request.Header),
		Tags:   client.Tags(request.Header),
		Header: request.Header, Request: parsed, Codec: codec, Release: release,
	}

	denied.RequestedModel = parsed.Model

	if failure = handler.decide(request, job, len(body), denied); failure != nil {
		release()

		return nil, failure
	}

	return job, nil
}

// bodyCode names why a body wasn't read.
func bodyCode(status int) protocol.Code {
	switch status {
	case http.StatusUnsupportedMediaType:
		return protocol.CodeUnsupportedEncoding
	case http.StatusRequestEntityTooLarge:
		return protocol.CodeTooLarge
	case http.StatusServiceUnavailable:
		return protocol.CodeBusy
	default:
		return protocol.CodeInvalidRequest
	}
}

// decide finds out where the request can go. Everything it asks the
// policies, it asks the same version of them.
func (handler *Handler) decide(request *http.Request, job *execute.Job, size int, denied *state.Denial) *protocol.Failure {
	ctx := request.Context()
	view := handler.decider.For(ctx, job.Principal)
	job.Policies = view.Policies()

	model := handler.realModel(request, view, job, size)
	denied.Model, denied.Trace.Renamed = view.Resolve(ctx, model), job.Renamed

	findings, failure := handler.checkRules(request, view, job, model)
	if failure != nil {
		// What the rule says is what the caller is told, so it holds
		// nothing they may not see.
		if failure.Code == protocol.CodePolicyDenied {
			denied.Trace.Refused = state.Reason{Code: state.ReasonRefusedPolicy, Name: failure.Problem.Error()}
		}

		return failure
	}

	decision, refusal := view.Decide(ctx, decide.Request{
		Model: model, Client: job.Client, Format: job.Request.Format, Operation: job.Operation,
		Tools: job.Request.Tools, OtherModels: job.Request.OtherModels, Stores: job.Request.Stores,
	})
	if refusal != nil {
		if refusal.Cause != nil {
			// A policy that can't be evaluated opens nothing. The cause
			// names rules and files, so it goes to the log only.
			handler.metrics.PolicyError(ctx)
			handler.logger.Ctx(ctx).Error("a policy about the route of the request failed", zap.String("request_id", job.RequestID), zap.Error(refusal.Cause))
		}

		handler.logger.Ctx(ctx).Warn("request refused", zap.String("request_id", job.RequestID), zap.String("user", job.Principal.ID),
			zap.String("model", job.Request.Model), zap.Int("status", refusal.Status), zap.Any("ruled_out", refusal.Dropped))

		// Every upstream that was ruled out says why, in route order.
		for _, dropped := range refusal.Dropped {
			if len(denied.Trace.Candidates) < state.MaxTraceCandidates {
				denied.Trace.Candidates = append(denied.Trace.Candidates, state.TraceCandidate{Upstream: dropped.Upstream, Outcome: state.OutcomeSkipped, Reason: dropped.Why})
			}
		}

		return &protocol.Failure{Status: refusal.Status, Code: refusal.Code, Problem: refusal.Problem, Final: refusal.Status == http.StatusForbidden}
	}

	job.Decision, job.Findings = decision, findings

	return nil
}

// realModel returns the name to decide about. An auto model becomes a real
// one, and a name that a rule answers with another model becomes that
// model, always the same within a session: another model would lose the
// cache and the reasoning.
func (handler *Handler) realModel(request *http.Request, view *decide.View, job *execute.Job, size int) string {
	ctx := request.Context()

	proposed, picked, isAuto := view.Pick(ctx, job.Request.Model, decide.Facts{PromptBytes: int64(size), Tools: job.Request.Tools, Effort: job.Request.Effort})
	if !isAuto {
		job.Renamed = view.Renamed(ctx, job.Request.Model)

		return handler.sameModel(request, view, job)
	}

	job.Renamed = picked

	if handler.autos == nil {
		return proposed
	}

	chosen, chooseErr := handler.autos.AutoModel(ctx, execute.SessionKey(job), view.Resolve(ctx, job.Request.Model), proposed)
	if chooseErr != nil {
		handler.logger.Ctx(ctx).Warn("the session's model is unknown", zap.Error(chooseErr))

		return proposed
	}

	if chosen != proposed {
		job.Renamed = state.Reason{Code: state.ReasonAutoSession, Name: chosen}
	}

	return chosen
}

// sameModel keeps a session on the model its name stood for when it
// started. A rule that answers the name with another model since then
// applies to the next session. A name that no rule answers with another
// model needs no memory, and a request outside a session has none.
func (handler *Handler) sameModel(request *http.Request, view *decide.View, job *execute.Job) string {
	ctx, name := request.Context(), job.Request.Model
	if job.Renamed.Code != state.ReasonAlias || handler.autos == nil {
		return name
	}

	chosen, chooseErr := handler.autos.AutoModel(ctx, execute.SessionKey(job), name, job.Renamed.Name)
	if chooseErr != nil {
		handler.logger.Ctx(ctx).Warn("the session's model is unknown", zap.Error(chooseErr))

		return name
	}

	// A model that left the inventory since can't be kept.
	if chosen == job.Renamed.Name || !view.Known(chosen) {
		return name
	}

	job.Renamed = state.Reason{Code: state.ReasonAliasSession, Name: chosen}

	return chosen
}

// checkRules evaluates the policy. If it fails, nothing goes ahead: a broken
// rule must not open the gateway.
func (handler *Handler) checkRules(request *http.Request, view *decide.View, job *execute.Job, model string) ([]state.Finding, *protocol.Failure) {
	if handler.rules == nil {
		return nil, nil
	}

	answering := view.Resolve(request.Context(), model)

	findings, denied, failed := handler.rules.Check(request.Context(), Facts{
		RequestID: job.RequestID, Principal: job.Principal, Client: job.Client, Format: job.Request.Format, RequestedModel: job.Request.Model,
		Model: answering, ModelGroups: handler.decider.Groups(answering), Policies: view.Policies(),
		Models: append([]string{job.Request.Model}, job.Request.OtherModels...), MCP: job.Request.MCP, Header: request.Header,
	})

	switch {
	case failed != nil:
		handler.metrics.PolicyError(request.Context())
		handler.logger.Ctx(request.Context()).Error("the request policy failed", zap.String("request_id", job.RequestID), zap.Error(failed))

		return nil, &protocol.Failure{Status: http.StatusServiceUnavailable, Code: protocol.CodePolicyUnavailable, Problem: humane.New("The gateway could not check its rules.", "Tell an administrator and give them the request ID.")}
	case denied != nil:
		handler.logger.Ctx(request.Context()).Warn("request denied by a policy", zap.String("request_id", job.RequestID), zap.String("user", job.Principal.ID), zap.Any("findings", findings))

		return nil, &protocol.Failure{Status: http.StatusForbidden, Final: true, Code: protocol.CodePolicyDenied, Problem: denied}
	default:
		return findings, nil
	}
}
