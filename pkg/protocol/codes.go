package protocol

import "net/http"

// ErrorHeader carries the Code of every error the gateway answers with,
// also when the body is a provider's own.
const ErrorHeader = "X-Aigw-Error"

// Code names what went wrong, for programs. A code never changes its
// meaning. The messages next to it are for people and can be reworded.
type Code string

// The codes. docs/guides/troubleshooting.md lists them, and a test compares
// the two.
const (
	// CodeSignIn is a request without a valid token.
	CodeSignIn Code = "sign_in_required"

	// CodeSignInUnavailable means that the identity provider can't be asked.
	CodeSignInUnavailable Code = "sign_in_unavailable"

	// CodeWrongAddress is a request to a host name that takes none.
	CodeWrongAddress Code = "wrong_address"

	// CodeUnknownEndpoint is a path the gateway doesn't serve.
	CodeUnknownEndpoint Code = "unknown_endpoint"

	// CodeInvalidRequest is a body the gateway can't read.
	CodeInvalidRequest Code = "invalid_request"

	// CodeUnsupportedEncoding is a compressed body.
	CodeUnsupportedEncoding Code = "unsupported_encoding"

	// CodeTooLarge is a body above the limit.
	CodeTooLarge Code = "request_too_large"

	// CodeBusy means that the replica has no memory left for another body.
	CodeBusy Code = "gateway_busy"

	// CodeUnknownModel is a model that isn't configured.
	CodeUnknownModel Code = "unknown_model"

	// CodeModelNotAllowed is a model the person's groups don't include.
	CodeModelNotAllowed Code = "model_not_allowed"

	// CodeUnsupportedByModel is a request no provider of the model offers
	// in the format it came in.
	CodeUnsupportedByModel Code = "unsupported_by_model"

	// CodeRetentionFeature is a feature that isn't known to work with zero
	// data retention.
	CodeRetentionFeature Code = "retention_feature"

	// CodeRetentionUnproven means that no provider confirms zero data
	// retention right now.
	CodeRetentionUnproven Code = "retention_unproven"

	// CodeNoProvider means that every provider of the model is ruled out.
	CodeNoProvider Code = "no_provider"

	// CodePolicyDenied is a request the organization's policy refuses.
	CodePolicyDenied Code = "policy_denied"

	// CodePolicyUnavailable means that the policy could not be evaluated.
	CodePolicyUnavailable Code = "policy_unavailable"

	// CodeSecret is a prompt with a secret in it.
	CodeSecret Code = "secret_in_prompt" //nolint:hardcodedcreds // The name of an error, not a credential.

	// CodeBlocked is a blocked account.
	CodeBlocked Code = "account_blocked"

	// CodeDeactivated is an account the identity provider disabled or
	// deleted.
	CodeDeactivated Code = "account_deactivated"

	// CodeNotProvisioned is an account the identity provider never sent,
	// on a gateway that lets in only those it sent.
	CodeNotProvisioned Code = "account_not_provisioned"

	// CodeBudget is a budget that is used up.
	CodeBudget Code = "budget_exhausted"

	// CodeBudgetModel is a budget that doesn't allow the model at all.
	CodeBudgetModel Code = "budget_excludes_model"

	// CodeConcurrency is one person with too many requests at once.
	CodeConcurrency Code = "too_many_requests"

	// CodeQuotaFull means that everyone together used up a model's quota.
	CodeQuotaFull Code = "quota_full"

	// CodeStateUnavailable means that the gateway can't check budgets.
	CodeStateUnavailable Code = "state_unavailable"

	// CodeUnsupportedRequest is a request that can't be put into the
	// provider's format.
	CodeUnsupportedRequest Code = "unsupported_request"

	// CodeUpstreamFailed means that no provider answered.
	CodeUpstreamFailed Code = "upstream_failed"

	// CodeUpstreamTimeout means that no provider answered in time.
	CodeUpstreamTimeout Code = "upstream_timeout"

	// CodeUpstreamAuth means that a provider refused the gateway's login.
	CodeUpstreamAuth Code = "upstream_auth" //nolint:hardcodedcreds // The name of an error, not a credential.

	// CodeUpstreamBrokeOff is an answer that ended early.
	CodeUpstreamBrokeOff Code = "upstream_broke_off"

	// CodeUpstreamError marks an error that is the provider's own, passed
	// on in its words. Only the header has it.
	CodeUpstreamError Code = "upstream_error"

	// CodeAnswerUntranslated is an answer the gateway couldn't put into the
	// client's format.
	CodeAnswerUntranslated Code = "answer_untranslated"

	// CodeGatewayError is any other failure inside the gateway.
	CodeGatewayError Code = "gateway_error"
)

// Codes returns every code the gateway can answer with.
func Codes() []Code {
	return []Code{
		CodeSignIn, CodeSignInUnavailable, CodeWrongAddress, CodeUnknownEndpoint, CodeInvalidRequest, CodeUnsupportedEncoding, CodeTooLarge,
		CodeBusy, CodeUnknownModel, CodeModelNotAllowed, CodeUnsupportedByModel, CodeRetentionFeature, CodeRetentionUnproven, CodeNoProvider,
		CodePolicyDenied, CodePolicyUnavailable, CodeSecret, CodeBlocked, CodeDeactivated, CodeNotProvisioned, CodeBudget, CodeBudgetModel, CodeConcurrency, CodeQuotaFull,
		CodeStateUnavailable, CodeUnsupportedRequest, CodeUpstreamFailed, CodeUpstreamTimeout, CodeUpstreamAuth, CodeUpstreamBrokeOff,
		CodeUpstreamError, CodeAnswerUntranslated, CodeGatewayError,
	}
}

// ErrorCode returns the failure's code. A failure without one gets the
// broadest code that fits its status, so that no answer goes without.
func (failure Failure) ErrorCode() Code {
	switch {
	case failure.Code != "":
		return failure.Code
	case failure.Budget:
		return CodeBudget
	case failure.Status == http.StatusUnauthorized:
		return CodeSignIn
	case failure.Status == http.StatusForbidden:
		return CodePolicyDenied
	case failure.Status == http.StatusNotFound:
		return CodeUnknownEndpoint
	case failure.Status == http.StatusRequestEntityTooLarge:
		return CodeTooLarge
	case failure.Status == http.StatusTooManyRequests:
		return CodeConcurrency
	case failure.Status >= http.StatusInternalServerError:
		return CodeGatewayError
	default:
		return CodeInvalidRequest
	}
}
