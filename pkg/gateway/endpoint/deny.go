package endpoint

import (
	"context"

	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// deny keeps the record of a refusal: the code the client got, and the
// reason behind it. The executor knows the reason of its own refusals, with
// their numbers. For the others the code of the error says it.
func (handler *Handler) deny(ctx context.Context, denied *state.Denial, status int, code protocol.Code, reason state.Reason) {
	if handler.denials == nil || denied.User == "" {
		return
	}

	// A rule that refused has said so already, with its own words.
	if reason.Code == "" {
		reason = denied.Trace.Refused
	}

	if reason.Code == "" {
		reason = reasonOf(code, denied)
	}

	denied.Status, denied.Error, denied.Trace.Refused = status, string(code), reason
	handler.denials.Record(ctx, *denied)
}

// reasonOf names why the handler refused a request, from the code of its
// error.
func reasonOf(code protocol.Code, denied *state.Denial) state.Reason {
	switch code {
	case protocol.CodeModelNotAllowed:
		return state.Reason{Code: state.ReasonRefusedAccess, Name: denied.Model}
	case protocol.CodePolicyDenied:
		return state.Reason{Code: state.ReasonRefusedPolicy}
	case protocol.CodeDeactivated:
		return state.Reason{Code: state.ReasonRefusedDeactivated}
	case protocol.CodeNotProvisioned:
		return state.Reason{Code: state.ReasonRefusedNotProvisioned}
	case protocol.CodeNoProvider, protocol.CodeRetentionUnproven, protocol.CodeUnsupportedByModel:
		return state.Reason{Code: state.ReasonRefusedNoUpstream, Name: string(code)}
	default:
		return state.Reason{Code: state.ReasonRefusedOther, Name: string(code)}
	}
}
