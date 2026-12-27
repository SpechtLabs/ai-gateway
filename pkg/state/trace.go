package state

import (
	"fmt"
	"strings"
	"time"
)

// The bounds of a trace. What doesn't fit is left out, the oldest first
// kept, so that a request with many failures can't grow its event.
const (
	// MaxTraceCandidates is how many upstreams a trace lists.
	MaxTraceCandidates = 12

	// MaxTraceChanges is how many changes a trace lists.
	MaxTraceChanges = 24

	// MaxTraceBudgets is how many budgets a trace lists.
	MaxTraceBudgets = 8
)

// ReasonCode names why the gateway did something with a request, for
// programs. A code never changes its meaning. The sentence next to it is
// for people and can be reworded.
type ReasonCode string

// The codes. docs/understanding/request-path.md lists them, and a test compares
// the two.
const (
	// ReasonAlias means that a rule answers the name the client sent with
	// another model.
	ReasonAlias ReasonCode = "alias"

	// ReasonAutoRule means that a rule of an automatic model picked.
	ReasonAutoRule ReasonCode = "auto_rule"

	// ReasonAutoDefault means that no rule of an automatic model fit.
	ReasonAutoDefault ReasonCode = "auto_default"

	// ReasonAutoSession means that the session keeps the model an automatic
	// model picked for it earlier.
	ReasonAutoSession ReasonCode = "auto_session"

	// ReasonAliasSession means that the session keeps the model its name
	// stood for when it started, although the rules now answer the name
	// with another one.
	ReasonAliasSession ReasonCode = "alias_session"

	// ReasonGrantRule is access through a rule of the policy about access:
	// it grants a model group that covers the model.
	ReasonGrantRule ReasonCode = "grant_rule"

	// ReasonRouteRule is the rule of the policy about models that says
	// where the model runs, and in which order.
	ReasonRouteRule ReasonCode = "route_rule"

	// ReasonUnavailable is an upstream the gateway can't use at all.
	ReasonUnavailable ReasonCode = "upstream_unavailable"

	// ReasonResidency is an upstream outside the region the data has to
	// stay in.
	ReasonResidency ReasonCode = "residency"

	// ReasonRetention is an upstream without a current proof of the
	// retention the request needs.
	ReasonRetention ReasonCode = "retention_unproven"

	// ReasonFormat is an upstream that can't take the request's format.
	ReasonFormat ReasonCode = "format_not_offered"

	// ReasonTranslation is an upstream that speaks another format than the
	// request has, and no rule allows the translation.
	ReasonTranslation ReasonCode = "translation_not_allowed"

	// ReasonOtherModel is an upstream without a further model the request
	// names.
	ReasonOtherModel ReasonCode = "model_not_offered"

	// ReasonBreaker is an upstream that is out after errors.
	ReasonBreaker ReasonCode = "breaker_open"

	// ReasonQuota is an upstream whose quota is used up to its mark.
	ReasonQuota ReasonCode = "quota_full"

	// ReasonFailedBefore is an upstream that failed for this request.
	ReasonFailedBefore ReasonCode = "failed_before"

	// ReasonSessionElsewhere is an upstream that was passed over because
	// the session runs at another.
	ReasonSessionElsewhere ReasonCode = "session_elsewhere"

	// ReasonNotNeeded is an upstream further down that nothing asked for.
	ReasonNotNeeded ReasonCode = "not_needed"

	// ReasonFirst is the first upstream in order.
	ReasonFirst ReasonCode = "first_in_order"

	// ReasonSession is the upstream the session runs at.
	ReasonSession ReasonCode = "session"

	// ReasonOrigin is the upstream that can read the encrypted content of
	// the request.
	ReasonOrigin ReasonCode = "reads_content"

	// ReasonOverflow is the next upstream after one whose quota is full.
	ReasonOverflow ReasonCode = "quota_overflow"

	// ReasonNextInOrder is the first upstream that isn't out.
	ReasonNextInOrder ReasonCode = "next_in_order"

	// ReasonLastResort is an upstream that is out, tried because every
	// other one is out as well.
	ReasonLastResort ReasonCode = "last_resort"

	// ReasonFailover is the upstream a request moved to after a failure.
	ReasonFailover ReasonCode = "failover"

	// ReasonRetry is another call to the same upstream.
	ReasonRetry ReasonCode = "retry"

	// ReasonReconvert is another call to the same upstream with all
	// encrypted content converted.
	ReasonReconvert ReasonCode = "reconvert"

	// ReasonSimplified is another call to the same upstream without what
	// only some providers of the model take.
	ReasonSimplified ReasonCode = "simplified"

	// ReasonMovedRefused is a call to another upstream, because the last
	// one refused something that others may take.
	ReasonMovedRefused ReasonCode = "moved_refused"

	// ReasonMoved is a call to another upstream after a failure.
	ReasonMoved ReasonCode = "moved"

	// ReasonStoppedFinal is a failure another upstream would repeat.
	ReasonStoppedFinal ReasonCode = "stopped_final"

	// ReasonStoppedNoFailover is a failure at an upstream with
	// `failover: off`.
	ReasonStoppedNoFailover ReasonCode = "stopped_no_failover"

	// ReasonStoppedNowhere is a failure with no upstream left.
	ReasonStoppedNowhere ReasonCode = "stopped_nowhere"

	// ReasonClientLeft is a call that ended because the client hung up.
	ReasonClientLeft ReasonCode = "client_left"

	// ReasonTranslated is a request sent in another format than it came in.
	ReasonTranslated ReasonCode = "translated"

	// ReasonParameterDropped is a parameter the upstream rejects.
	ReasonParameterDropped ReasonCode = "parameter_dropped"

	// ReasonBetasDropped are betas the upstream doesn't know.
	ReasonBetasDropped ReasonCode = "betas_dropped"

	// ReasonBetasMoved are betas that went into the body, because the
	// upstream reads them there.
	ReasonBetasMoved ReasonCode = "betas_moved"

	// ReasonCachePoints are cache points the gateway added.
	ReasonCachePoints ReasonCode = "cache_points_added"

	// ReasonSearch is a web search the gateway ran for the upstream.
	ReasonSearch ReasonCode = "web_search_intercepted"

	// ReasonSearchOnly is a web search the client asked the gateway for,
	// without a model.
	ReasonSearchOnly ReasonCode = "web_search_only"

	// ReasonMaxOutput is an output limit the gateway set, because the
	// upstream's format needs one.
	ReasonMaxOutput ReasonCode = "default_max_output"

	// ReasonOpened is sealed reasoning the gateway opened or replaced,
	// because the upstream could not have read it.
	ReasonOpened ReasonCode = "reasoning_opened"

	// ReasonSealed is reasoning in the answer that the gateway sealed.
	ReasonSealed ReasonCode = "reasoning_sealed"

	// ReasonRedacted is a secret the gateway replaced in the request.
	ReasonRedacted ReasonCode = "secret_redacted"

	// ReasonDegraded is a request a replica decided by itself, because the
	// shared state did not answer.
	ReasonDegraded ReasonCode = "state_unavailable"

	// ReasonRefusedAccess is a model no grant lets the person use.
	ReasonRefusedAccess ReasonCode = "refused_model_access"

	// ReasonRefusedPolicy is a rule of the request policy that said no.
	ReasonRefusedPolicy ReasonCode = "refused_policy"

	// ReasonRefusedBudget is a budget that is used up.
	ReasonRefusedBudget ReasonCode = "refused_budget"

	// ReasonRefusedBudgetModel is a budget that has nothing for the model.
	ReasonRefusedBudgetModel ReasonCode = "refused_budget_model"

	// ReasonRefusedBlocked is an account an administrator blocked.
	ReasonRefusedBlocked ReasonCode = "refused_blocked"

	// ReasonRefusedDeactivated is an account the identity provider
	// disabled or removed.
	ReasonRefusedDeactivated ReasonCode = "refused_deactivated"

	// ReasonRefusedNotProvisioned is an account the identity provider
	// hasn't assigned to the gateway.
	ReasonRefusedNotProvisioned ReasonCode = "refused_not_provisioned"

	// ReasonRefusedBusy is a person with too many requests at once.
	ReasonRefusedBusy ReasonCode = "refused_concurrency"

	// ReasonRefusedQuota is a model whose upstreams were all at their
	// quota.
	ReasonRefusedQuota ReasonCode = "refused_quota_full"

	// ReasonRefusedNoUpstream is a request no upstream may serve. Each
	// candidate says why.
	ReasonRefusedNoUpstream ReasonCode = "refused_no_upstream"

	// ReasonRefusedLeak is a request with a secret, on a gateway that
	// refuses those.
	ReasonRefusedLeak ReasonCode = "refused_secret"

	// ReasonRefusedOther is any other refusal, named by its error code.
	ReasonRefusedOther ReasonCode = "refused_other"
)

// Reason is a code with the facts it was decided on. Which facts are set
// depends on the code.
type Reason struct {
	// Code names the reason.
	Code ReasonCode `json:"code"`

	// Name is what the reason is about: a model, a model group, a format, a
	// parameter or an upstream.
	Name string `json:"name,omitempty"`

	// Detail is a second name: the group a grant is for, the format a
	// request was translated to, a kind of failure.
	Detail string `json:"detail,omitempty"`

	// Number is a count or a size.
	Number int64 `json:"number,omitempty"`

	// Since is a moment in Unix seconds.
	Since int64 `json:"since,omitempty"`

	// Used and Limit are tokens a minute of a quota.
	Used int64 `json:"used,omitempty"`

	// Limit is the quota the gateway trusts.
	Limit int64 `json:"limit,omitempty"`

	// Percent is the share of the limit at which the upstream takes no more.
	Percent int64 `json:"percent,omitempty"`
}

// Outcome says what became of a candidate.
type Outcome string

// The outcomes.
const (
	// OutcomeCalled got at least one call.
	OutcomeCalled Outcome = "called"

	// OutcomeSkipped was ruled out.
	OutcomeSkipped Outcome = "skipped"

	// OutcomeUnused was never needed.
	OutcomeUnused Outcome = "unused"
)

// TraceCandidate is an upstream the model could have run at.
type TraceCandidate struct {
	// Upstream is its configured name.
	Upstream string `json:"upstream"`

	// ModelID is the name of the model there.
	ModelID string `json:"modelId,omitempty"`

	// Outcome says what became of it.
	Outcome Outcome `json:"outcome"`

	// Reason says why.
	Reason Reason `json:"reason,omitzero"`
}

// TraceCall is one call to a provider.
type TraceCall struct {
	// Upstream is where it went.
	Upstream string `json:"upstream"`

	// ModelID is the string the provider received.
	ModelID string `json:"modelId,omitempty"`

	// Endpoint is the API of the provider, where it has more than one.
	Endpoint string `json:"endpoint,omitempty"`

	// Format is the format that was sent.
	Format string `json:"format,omitempty"`

	// Status is the HTTP status, or 0 if none came.
	Status int `json:"status"`

	// Error is the kind of failure.
	Error FailureKind `json:"error,omitempty"`

	// FirstByteMillis is the time until the provider began to answer.
	FirstByteMillis int64 `json:"firstByteMillis,omitempty"`

	// DurationMillis is the time until the call ended.
	DurationMillis int64 `json:"durationMillis"`

	// RequestID is the provider's own ID of the call.
	RequestID string `json:"requestId,omitempty"`

	// Next says why another call followed, or why none did after a failure.
	Next Reason `json:"next,omitzero"`
}

// TraceBudget is what a request took from one budget.
type TraceBudget struct {
	// Name is the budget.
	Name string `json:"name"`

	// Reserved was held back when the request started.
	Reserved int64 `json:"reservedMicros"`

	// Settled was charged when it ended.
	Settled int64 `json:"settledMicros"`
}

// Trace says why a request went where it went.
type Trace struct {
	// Renamed says how the name the client sent became the model. It is
	// empty when the client sent the model's own name.
	Renamed Reason `json:"renamed,omitzero"`

	// Allowed says what let the person use the model.
	Allowed Reason `json:"allowed,omitzero"`

	// Routed says which rule gave the upstreams and their order. It is
	// empty when no rule routes the model.
	Routed Reason `json:"routed,omitzero"`

	// Candidates are the upstreams of the model in route order.
	Candidates []TraceCandidate `json:"candidates,omitempty"`

	// Calls are the calls to providers in order, at most MaxTried.
	Calls []TraceCall `json:"calls,omitempty"`

	// Changes are what the gateway changed about the request or the answer.
	Changes []Reason `json:"changes,omitempty"`

	// Budgets are the budgets the request was held against.
	Budgets []TraceBudget `json:"budgets,omitempty"`

	// Refused says why the gateway refused the request, where it did. No
	// provider was called then, or none after the refusal.
	Refused Reason `json:"refused,omitzero"`

	// ZeroRetention is set when a rule said that nobody may store the
	// request. Only upstreams proven to keep nothing could serve it, and
	// the gateway kept nothing of it either, whatever `store.content` says.
	ZeroRetention bool `json:"zeroRetention,omitempty"`
}

// Sentence says the reason to a person.
func (reason Reason) Sentence() string {
	write, known := sentences[reason.Code]
	if !known {
		return string(reason.Code)
	}

	return write(reason)
}

// ReasonCodes returns every code with what it means in general, for the
// documentation.
func ReasonCodes() map[ReasonCode]string {
	meanings := make(map[ReasonCode]string, len(sentences))
	for code, write := range sentences {
		meanings[code] = write(Reason{Code: code})
	}

	return meanings
}

func fixed(sentence string) func(Reason) string {
	return func(Reason) string { return sentence }
}

// named writes a sentence with the reason's name in it, and another one
// when the name is unknown.
func named(with, without string) func(Reason) string {
	return func(reason Reason) string {
		if reason.Name == "" {
			return without
		}

		return fmt.Sprintf(with, reason.Name)
	}
}

func counted(with, without string) func(Reason) string {
	return func(reason Reason) string {
		if reason.Number == 0 {
			return without
		}

		return fmt.Sprintf(with, reason.Number)
	}
}

func clock(seconds int64) string {
	return time.Unix(seconds, 0).UTC().Format("15:04:05 UTC")
}

// sentences is fixed. Nothing writes to it.
var sentences = map[ReasonCode]func(Reason) string{
	ReasonAlias: func(reason Reason) string {
		switch {
		case reason.Name == "":
			return "A rule answers the name with another model."
		case reason.Detail == "":
			return fmt.Sprintf("A rule answers the name with %q.", reason.Name)
		default:
			return fmt.Sprintf("The rule at %s answers the name with %q.", reason.Detail, reason.Name)
		}
	},
	ReasonAliasSession: named("The session keeps %q, which its name stood for when it started.", "The session keeps the model its name stood for when it started."),
	ReasonAutoRule: func(reason Reason) string {
		if reason.Name == "" {
			return "A rule of the automatic model picked the model, from the size of the request, its tools and its effort."
		}

		facts := []string{fmt.Sprintf("%d bytes", reason.Used)}
		if reason.Detail != "" {
			facts = append(facts, strings.Split(reason.Detail, ",")...)
		}

		return fmt.Sprintf("Rule %d of the automatic model picked %q: the request has %s.", reason.Number, reason.Name, strings.Join(facts, ", "))
	},
	ReasonAutoDefault: named("No rule of the automatic model fit, so its default %q ran.", "No rule of the automatic model fit, so its default ran."),
	ReasonAutoSession: named("The session keeps %q, which the automatic model picked for it earlier.", "The session keeps the model the automatic model picked for it earlier."),
	ReasonGrantRule: func(reason Reason) string {
		switch {
		case reason.Name == "":
			return "A rule of the policy about access grants a model group that covers the model."
		case reason.Detail == "":
			return fmt.Sprintf("A rule of the policy about access grants the models of %q.", reason.Name)
		default:
			return fmt.Sprintf("The rule at %s grants the models of %q.", reason.Detail, reason.Name)
		}
	},
	ReasonRouteRule: func(reason Reason) string {
		if reason.Detail == "" {
			return "A rule of the policy about models says where the model runs, and in which order."
		}

		return fmt.Sprintf("The rule at %s says where the model runs, and in which order.", reason.Detail)
	},
	ReasonUnavailable: fixed("The gateway can't use this upstream right now: it has no credential or no client for it."),
	ReasonResidency:   named("The data has to stay in %q, and this upstream is somewhere else.", "The data has to stay in a region, and this upstream is somewhere else."),
	ReasonRetention:   named("The request needs retention %q, and nothing proves it for this upstream right now.", "Nothing proves the retention the request needs for this upstream right now."),
	ReasonFormat:      named("It can't take a request in the format %q.", "It can't take a request in this format."),
	ReasonTranslation: named("No rule of the policy about translation lets a request in the format %q reach it.", "No rule of the policy about translation lets the request's format reach it."),
	ReasonOtherModel:  named("It doesn't offer %q, which the request names as well.", "It doesn't offer a further model the request names."),
	ReasonBreaker: func(reason Reason) string {
		if reason.Since == 0 {
			return "It is out after errors."
		}

		return fmt.Sprintf("It is out after errors since %s.", clock(reason.Since))
	},
	ReasonQuota: func(reason Reason) string {
		if reason.Limit == 0 {
			return "Its quota is used up to the mark at which it takes no more."
		}

		return fmt.Sprintf("Its quota is at %d of %d tokens a minute, and with this request it would pass the mark of %d%%.", reason.Used, reason.Limit, reason.Percent)
	},
	ReasonFailedBefore:     fixed("It failed for this request already."),
	ReasonSessionElsewhere: named("The session runs at %q, which comes first for it.", "The session runs at another upstream, which comes first for it."),
	ReasonNotNeeded:        fixed("An upstream before it answered."),
	ReasonFirst:            fixed("It is the first upstream in order."),
	ReasonSession:          fixed("The session runs here, and moving it would lose the provider's cache."),
	ReasonOrigin:           fixed("It can read the encrypted content of the request."),
	ReasonOverflow:         fixed("The quota of the upstreams before it is used up."),
	ReasonNextInOrder:      fixed("It is the first upstream in order that isn't out."),
	ReasonLastResort:       fixed("Every upstream is out after errors, and this one comes back first. Trying it beats refusing."),
	ReasonFailover:         named("The request moved here after %q failed.", "The request moved here after another upstream failed."),
	ReasonRetry:            detailed("The same upstream was called again after this failure (%s).", "The same upstream was called again."),
	ReasonReconvert:        fixed("The upstream refused encrypted content, so it was called again with all of it converted."),
	ReasonSimplified: named("The upstream refused %s, so it was called again without what only some providers take.",
		"The upstream refused a part of the request, so it was called again without what only some providers take."),
	ReasonMovedRefused: named("The upstream refused %s, which another one may take, so the request moved there.",
		"The upstream refused something another one may take, so the request moved there."),
	ReasonMoved:             detailed("The request moved to another upstream after this failure (%s).", "The request moved to another upstream."),
	ReasonStoppedFinal:      fixed("Another upstream would have answered the same, so the request ended here."),
	ReasonStoppedNoFailover: fixed("This upstream has `failover: off`, so its answer went to the client as it was."),
	ReasonStoppedNowhere: func(reason Reason) string {
		if reason.Name == "" {
			return "No other upstream was left."
		}

		return fmt.Sprintf("The upstream refused %s, and no other upstream was left.", reason.Name)
	},
	ReasonClientLeft: fixed("The client hung up."),
	ReasonTranslated: func(reason Reason) string {
		if reason.Name == "" {
			return "The request was translated into the format of the upstream, and the answer back."
		}

		return fmt.Sprintf("The request was translated from %q to %q, and the answer back.", reason.Name, reason.Detail)
	},
	ReasonParameterDropped: named("The parameter %q was left out, because the upstream rejects it.", "A parameter was left out, because the upstream rejects it."),
	ReasonBetasDropped:     named("These betas were left out, because the upstream doesn't know them: %s.", "Betas were left out, because the upstream doesn't know them."),
	ReasonBetasMoved:       named("These betas went into the body, where the upstream reads them: %s.", "Betas went into the body, where the upstream reads them."),
	ReasonCachePoints:      counted("%d cache points were added.", "Cache points were added."),
	ReasonSearch:           counted("Web searches the gateway ran itself, because the upstream has none: %d.", "The gateway ran the web searches itself, because the upstream has no web search."),
	ReasonSearchOnly:       counted("Web searches the gateway ran for the client: %d. No upstream was needed.", "The client asked for web searches only. No upstream was needed."),
	ReasonMaxOutput:        counted("The output limit was set to %d tokens, because the upstream's format needs one.", "An output limit was set, because the upstream's format needs one."),
	ReasonOpened:           counted("%d pieces of sealed reasoning were opened or replaced, because the upstream could not have read them.", "Sealed reasoning was opened or replaced, because the upstream could not have read it."),
	ReasonSealed:           fixed("The reasoning in the answer was sealed, so that only this person's later requests can use it."),
	ReasonRedacted:         fixed("A secret in the request was replaced before it left."),
	ReasonDegraded:         fixed("The shared state did not answer, so this replica decided by itself."),

	ReasonRefusedAccess:         named("No rule of the policy about access grants the person a model group with %q.", "No rule of the policy about access grants the person a model group with the model."),
	ReasonRefusedPolicy:         named("A rule of the request policy refused it: %s", "A rule of the request policy refused it."),
	ReasonRefusedBudget:         spent,
	ReasonRefusedBudgetModel:    named("The budget %q has nothing for this model.", "A budget has nothing for this model."),
	ReasonRefusedBlocked:        fixed("An administrator blocked the account."),
	ReasonRefusedDeactivated:    fixed("The identity provider disabled or removed the account."),
	ReasonRefusedNotProvisioned: fixed("The identity provider hasn't assigned the account to the gateway."),
	ReasonRefusedBusy:           fixed("The person had too many requests running at once."),
	ReasonRefusedQuota:          fixed("Every upstream of the model was at its quota."),
	ReasonRefusedNoUpstream:     fixed("No upstream may serve this request, and each one says why."),
	ReasonRefusedLeak:           fixed("The request held a secret, and the gateway is set to refuse those."),
	ReasonRefusedOther:          named("The gateway refused the request with the error %q.", "The gateway refused the request."),
}

// spent says that a budget is used up, with the money where it is known.
// Used and Limit are millionths of a US dollar here.
func spent(reason Reason) string {
	switch {
	case reason.Name == "":
		return "A budget is used up."
	case reason.Limit == 0:
		return fmt.Sprintf("The budget %q is used up.", reason.Name)
	default:
		return fmt.Sprintf("The budget %q is used up: %s of %s.", reason.Name, dollars(reason.Used), dollars(reason.Limit))
	}
}

// dollars writes millionths of a US dollar with two decimals, without a
// float on the way.
func dollars(micros int64) string {
	const cent = 10_000

	cents := micros / cent

	return fmt.Sprintf("$%d.%02d", cents/100, cents%100) //nolint:mnd // A hundred cents.
}

func detailed(with, without string) func(Reason) string {
	return func(reason Reason) string {
		if reason.Detail == "" {
			return without
		}

		return fmt.Sprintf(with, reason.Detail)
	}
}
