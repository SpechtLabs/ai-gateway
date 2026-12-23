package state

import (
	"time"

	"github.com/spechtlabs/ai-gateway/pkg/guard/retention"
	"github.com/spechtlabs/ai-gateway/pkg/metering/cost"
)

// Verdict is the answer to the start of a request.
type Verdict string

// The verdicts.
const (
	// VerdictOK lets the request go ahead.
	VerdictOK Verdict = "ok"

	// VerdictBlocked means that an admin blocked the user.
	VerdictBlocked Verdict = "blocked"

	// VerdictBudget means that a budget is used up.
	VerdictBudget Verdict = "budget"

	// VerdictBusy means that the user has too many requests in flight.
	VerdictBusy Verdict = "busy"

	// VerdictFull means that the quota of every upstream is used up.
	VerdictFull Verdict = "full"

	// VerdictNone means that no upstream is left to try.
	VerdictNone Verdict = "none"

	// VerdictRebuilding means that Redis came back empty and a worker has
	// to restore it first. Going ahead would give everyone a fresh budget.
	VerdictRebuilding Verdict = "rebuilding"

	// VerdictNoLease means that this replica counts as dead, so a worker
	// would settle the request while it runs.
	VerdictNoLease Verdict = "no_lease"
)

// Budget is one budget a request counts against.
type Budget struct {
	// Name is the budget's name.
	Name string `json:"name"`

	// Limit is the most the user can spend in a window.
	Limit cost.Micros `json:"limit"`

	// Unlimited only counts.
	Unlimited bool `json:"unlimited"`

	// Start and End bound a fixed window, in Unix seconds.
	Start int64 `json:"start"`

	// End is when a fixed window is over.
	End int64 `json:"end"`

	// Duration is the length of a session window, in seconds. It opens with
	// the first request.
	Duration int64 `json:"duration"`
}

// BudgetState is a budget with what was spent.
type BudgetState struct {
	// Name is the budget's name.
	Name string `json:"name"`

	// Spent is the sum in this window.
	Spent cost.Micros `json:"spent"`

	// Limit includes grants.
	Limit cost.Micros `json:"limit"`

	// Granted is the part that comes from grants.
	Granted cost.Micros `json:"granted"`

	// Unlimited only counts.
	Unlimited bool `json:"unlimited"`

	// End is when the window is over, in Unix seconds. 0 means that a
	// session window isn't open.
	End int64 `json:"end"`
}

// Pool is the token quota of a model at an upstream.
type Pool struct {
	// Limit is the most per minute.
	Limit int64 `json:"limit"`

	// Output is reserved for the answer, where the provider does the same.
	Output int64 `json:"output"`

	// CountsCache is set when cached input uses quota too.
	CountsCache bool `json:"countsCache"`

	// NewUntil is the share that new sessions may fill, from 0 to 1.
	NewUntil float64 `json:"newUntil"`

	// RunningUntil is the share that running sessions may fill.
	RunningUntil float64 `json:"runningUntil"`
}

// Candidate is an upstream that may serve a request.
type Candidate struct {
	// Upstream is the configured name.
	Upstream string `json:"upstream"`

	// ModelID is the string the provider receives.
	ModelID string `json:"modelId"`

	// Pool is set when the upstream has a quota.
	Pool *Pool `json:"pool,omitempty"`
}

// Start describes a request about to begin.
type Start struct {
	// Replica is the process that handles the request.
	Replica string `json:"replica"`

	// MaxConcurrent limits the user's requests in flight.
	MaxConcurrent int64 `json:"maxConcurrent"`

	// Estimate is charged if the replica dies.
	Estimate cost.Micros `json:"estimate"`

	// Budgets have to have room.
	Budgets []Budget `json:"budgets,omitempty"`

	// Candidates are in order of preference.
	Candidates []Candidate `json:"candidates"`

	// InputTokens is the estimated size of the whole prompt.
	InputTokens int64 `json:"inputTokens"`

	// Session is the key of the conversation. It includes the user. Empty
	// means that the request stands alone.
	Session string `json:"session"`

	// Origins are the upstreams that can read the encrypted parts of the
	// request, the most recent first. One of them should go first.
	Origins []string `json:"origins,omitempty"`

	// Event holds what is known already, in case the replica dies.
	Event Event `json:"-"`
}

// Started is the answer to a start.
type Started struct {
	// Verdict says whether the request may go ahead.
	Verdict Verdict `json:"verdict"`

	// Candidate is the index of the chosen upstream.
	Candidate int `json:"candidate"`

	// Budgets are in the order they were sent.
	Budgets []BudgetState `json:"budgets"`

	// Exhausted is the index of the budget without room.
	Exhausted int `json:"exhausted"`

	// RetryAfter is in seconds, for VerdictFull.
	RetryAfter int64 `json:"retryAfter"`

	// Reason is why an admin blocked the user.
	Reason string `json:"reason"`

	// Skipped says why upstreams before the chosen one were left out.
	Skipped map[string]string `json:"skipped"`

	// Why says the same with a code and its numbers, for the trace.
	Why map[string]Reason `json:"why,omitempty"`

	// Home is the upstream the session runs at, if it has one.
	Home string `json:"home,omitempty"`

	// Reads is the upstream that was preferred because it can read the
	// encrypted content of the request, where that isn't Home.
	Reads string `json:"reads,omitempty"`

	// LastResort is set when the chosen upstream is out after errors, like
	// every other one.
	LastResort bool `json:"lastResort,omitempty"`

	// Degraded is set when Redis didn't answer and the replica decided by
	// itself.
	Degraded bool `json:"degraded"`
}

// FailureKind is a kind of upstream error.
type FailureKind string

// The kinds of upstream error.
const (
	// FailureRateLimit is a 429.
	FailureRateLimit FailureKind = "rate_limit"

	// FailureServer is a 5xx or a broken connection.
	FailureServer FailureKind = "server_error"

	// FailureTimeout is a missing first byte.
	FailureTimeout FailureKind = "timeout"

	// FailureAuth is a refused login.
	FailureAuth FailureKind = "auth"

	// FailureStream is an answer that began and then broke off, or carried
	// the provider's error inside. It never takes a model out, because the
	// circuit breaker only counts calls that got no answer.
	FailureStream FailureKind = "stream"
)

// Side says whose a failed request is.
type Side string

// The sides.
const (
	// SideProvider is a provider that didn't answer, answered with its own
	// error, was too busy, or broke off in the middle of an answer.
	SideProvider Side = "provider"

	// SideGateway is the gateway itself: an error inside it, or its own
	// login at a provider was refused.
	SideGateway Side = "gateway"

	// SideRule is the gateway saying no as it was set up to: a budget, a
	// policy, a quota.
	SideRule Side = "rule"

	// SideRequest is a request nobody can answer, or a client that left.
	SideRequest Side = "request"
)

// firstErrorStatus is the first HTTP status that means an error.
const firstErrorStatus = 400

// MaxTags is how many tags an event keeps.
const MaxTags = 8

// MaxTried is how many calls to providers an event lists. Retries are
// bounded by the configuration, so more than this is a mistake there.
const MaxTried = 16

// Attempt is one call to a provider within a request.
type Attempt struct {
	// Upstream is the configured name.
	Upstream string `json:"upstream"`

	// Kind is how the call failed. It is empty when the provider answered,
	// also with an error that is the request's own, such as a 400.
	Kind FailureKind `json:"kind,omitempty"`

	// Status is what the provider answered with, when it did.
	Status int `json:"status,omitempty"`

	// Millis is the time until the first byte, or until the call failed.
	Millis int64 `json:"millis"`
}

// Failed reports whether the call didn't lead to an answer.
func (attempt Attempt) Failed() bool {
	return attempt.Kind != "" || attempt.Status >= firstErrorStatus
}

// Failure is an error of an upstream.
type Failure struct {
	// Upstream is the configured name.
	Upstream string

	// ModelID is the string the provider received.
	ModelID string

	// Kind is the kind of error.
	Kind FailureKind

	// Model is the configured name, for the history of the breaker.
	Model string

	// Status is what the provider answered with, 0 without an answer.
	Status int

	// Message is what the provider said, shortened and without secrets or
	// anything a request contained.
	Message string

	// RequestID is the request that failed.
	RequestID string

	// OpenAfter is how many in a row take the model out. 0 never does.
	OpenAfter int64

	// OpenFor is how long it stays out.
	OpenFor time.Duration

	// LowerQuota is set when a 429 came although the pool had room. The
	// gateway then trusts the pool's limit less for some minutes.
	LowerQuota bool
}

// Refusal counts requests that were refused before they started, in one
// minute, for one reason.
type Refusal struct {
	// Source is the process that counted, set when read back.
	Source string

	// Minute is the start of the minute in Unix seconds.
	Minute int64

	// Side says whose the refusal is.
	Side Side

	// Code is the error code the clients got.
	Code string

	// Count is how many the source refused in that minute so far.
	Count int64
}

// Break is one time a model was taken out at an upstream.
type Break struct {
	// ID orders the breaks and names one for Forget.
	ID string `json:"-"`

	// Upstream is the configured name.
	Upstream string `json:"upstream"`

	// ModelID is the string the provider receives.
	ModelID string `json:"modelId"`

	// Model is the configured name of the request that tripped it.
	Model string `json:"model"`

	// OpenedAt is when the model was taken out. Being taken out again
	// before a request was answered there goes on with the same break.
	OpenedAt time.Time `json:"openedAt"`

	// Until is when requests go there again.
	Until time.Time `json:"until"`

	// ClosedAt is when a request was answered there again, which ended the
	// break. An entry with it says nothing else: it closes the break with
	// the same upstream, model and OpenedAt.
	ClosedAt time.Time `json:"closedAt"`

	// Kind is the kind of failure that did it.
	Kind FailureKind `json:"kind"`

	// Failures is how many calls failed in a row until the model was taken
	// out, added up over the times it was taken out in this break.
	Failures int64 `json:"failures"`

	// Status is what the provider last answered with, 0 without an answer.
	Status int `json:"status"`

	// Message is what the provider last said, shortened and without
	// secrets.
	Message string `json:"message"`

	// RequestID is the last request that failed that way.
	RequestID string `json:"requestId"`
}

// Kind says how sure a cost is.
type Kind string

// The kinds of cost.
const (
	// KindFinal is the cost of the usage the provider reported.
	KindFinal Kind = "final"

	// KindPartial belongs to a stream that broke off. Its output is guessed
	// from what was sent.
	KindPartial Kind = "partial"

	// KindEstimated was charged by a worker for a dead replica.
	KindEstimated Kind = "estimated"
)

// Settlement is the end of a request.
type Settlement struct {
	// Replica is the process the request was started on.
	Replica string

	// Budgets are charged when Redis doesn't know the request, because it
	// was away when the request started.
	Budgets []Budget

	// QuotaTokens is what the request used of the pool in the end.
	QuotaTokens int64

	// Healthy is set when the upstream answered well.
	Healthy bool

	// Session is the key of the conversation.
	Session string

	// Late is set when the request could not be settled at its end and
	// went into the log. Somebody may import that log days later, so the
	// shared state remembers for longer that it was charged.
	Late bool

	// Event holds the request's facts, its cost included.
	Event Event
}

// Finding is a decision of a policy about a request.
type Finding struct {
	// Decision is what the policy chose, such as `flag`.
	Decision string `json:"decision"`

	// Reason is the rule's reason code.
	Reason string `json:"reason"`

	// Rule is the file and line of the rule.
	Rule string `json:"rule,omitempty"`

	// Detector is set for secrets.
	Detector string `json:"detector,omitempty"`
}

// Event is the record of one request. It never contains prompts, responses
// or tool arguments.
type Event struct {
	// RequestID is unique. Two events with the same one correct each other.
	RequestID string `json:"requestId"`

	// StartedAt is when the gateway received the request.
	StartedAt time.Time `json:"startedAt"`

	// User is the ID of the caller.
	User string `json:"user"`

	// UserName is for display.
	UserName string `json:"userName,omitempty"`

	// Groups are the caller's groups.
	Groups []string `json:"groups,omitempty"`

	// Client names the program.
	Client string `json:"client,omitempty"`

	// ClientVersion is the program's version.
	ClientVersion string `json:"clientVersion,omitempty"`

	// Session groups the requests of one conversation.
	Session string `json:"session,omitempty"`

	// Agent is the subagent within the session.
	Agent string `json:"agent,omitempty"`

	// AgentName is what the program calls the subagent or its kind.
	AgentName string `json:"agentName,omitempty"`

	// AgentParent is the subagent that started this one. It is empty below
	// the main agent.
	AgentParent string `json:"agentParent,omitempty"`

	// Endpoint is the API that was called.
	Endpoint string `json:"endpoint"`

	// RequestedModel is the name the client sent.
	RequestedModel string `json:"requestedModel"`

	// Model is the model behind it.
	Model string `json:"model"`

	// Upstream is where it ran.
	Upstream string `json:"upstream"`

	// ModelID is the string the provider received.
	ModelID string `json:"modelId"`

	// UpstreamRequestID is the provider's own ID, to find the user behind a
	// case the provider reports.
	UpstreamRequestID string `json:"upstreamRequestId,omitempty"`

	// Retention is what the upstream was proven to keep.
	Retention retention.Level `json:"retention"`

	// Proof says how that was found out.
	Proof string `json:"proof,omitempty"`

	// Status is the HTTP status the client received.
	Status int `json:"status"`

	// Error is a short code of what went wrong.
	Error string `json:"error,omitempty"`

	// Side says whose failure it was. It is empty for a request that
	// worked.
	Side Side `json:"side,omitempty"`

	// Attempts counts the calls to providers.
	Attempts int `json:"attempts,omitempty"`

	// Tags are the tags the client put on the request, at most MaxTags.
	// They are claims of the client and never become a metric label.
	Tags []string `json:"tags,omitempty"`

	// Tried lists the calls to providers in order, at most MaxTried.
	Tried []Attempt `json:"tried,omitempty"`

	// Trace says why the request went where it went. A request that never
	// started has none.
	Trace *Trace `json:"trace,omitempty"`

	// Searches counts web searches the gateway ran.
	Searches int `json:"searches,omitempty"`

	// Converted counts the encrypted items the upstream could not have read.
	Converted int `json:"converted,omitempty"`

	// Dropped names the parameters that were left out. It never holds their
	// values.
	Dropped []string `json:"dropped,omitempty"`

	// FirstByteMillis is the time until the upstream answered.
	FirstByteMillis int64 `json:"firstByteMillis"`

	// DurationMillis is the time until the last byte.
	DurationMillis int64 `json:"durationMillis"`

	// Usage counts the tokens.
	Usage cost.Usage `json:"usage"`

	// Cost is what was charged.
	Cost cost.Micros `json:"costMicros"`

	// Kind says how sure the cost is.
	Kind Kind `json:"kind"`

	// Findings lists what policies and secret detection reported.
	Findings []Finding `json:"findings,omitempty"`
}

// Charge is one window that was charged.
type Charge struct {
	// Budget is the budget's name.
	Budget string `json:"budget"`

	// Start and End bound the window, in Unix seconds.
	Start int64 `json:"start"`

	// End is when the window is over.
	End int64 `json:"end"`
}

// Charged is a usage event with what it changed.
type Charged struct {
	// ID is the event's place in the stream.
	ID string

	// Difference is what this event added to the spend.
	Difference cost.Micros

	// Charges are the windows it was added to.
	Charges []Charge

	// Event is the request.
	Event Event
}

// Spend is what a user spent in one window.
type Spend struct {
	// User is the user's ID.
	User string

	// Charge is the window.
	Charge Charge

	// Spent is the sum.
	Spent cost.Micros

	// Granted is the sum of the grants.
	Granted cost.Micros

	// Session is set for session windows, which have to be opened again.
	Session bool
}

// Restored is what a worker puts into an empty Redis.
type Restored struct {
	// Spends are the windows that are still open.
	Spends []Spend

	// Blocked maps users to reasons.
	Blocked map[string]string

	// Totals are the sums of all users by day, such as `2026-12-17`.
	Totals map[string]cost.Micros
}

// The documents workers publish.
const (
	// DocumentLimits is the file with limits of single users.
	DocumentLimits = "limits"

	// DocumentPolicies is the zip file with policies.
	DocumentPolicies = "policies"

	// DocumentPrices holds the current prices.
	DocumentPrices = "prices"

	// DocumentShadow is the shadow run that is on.
	DocumentShadow = "shadow"

	// DocumentCandidatePolicies is a zip file with policies to try out.
	DocumentCandidatePolicies = "candidate-policies"

	// DocumentDirectory holds the users and groups an identity provider
	// sent by SCIM.
	DocumentDirectory = "directory"

	// DocumentTools holds the approved tool definitions of the MCP
	// servers.
	DocumentTools = "mcp-tools"

	// DocumentStops holds what administrators switched off about MCP.
	DocumentStops = "mcp-stops"
)

// Document is something every replica loads.
type Document struct {
	// Name is one of the constants above.
	Name string

	// Version changes with the content.
	Version string

	// Content is the document itself.
	Content []byte
}

// Snapshot is what every replica looks at all the time.
type Snapshot struct {
	// Incomplete is set while Redis is empty and no worker has filled it.
	// Blocked and Totals say nothing then.
	Incomplete bool

	// Proofs are the last proof of every upstream.
	Proofs []retention.Proof

	// Blocked maps users to reasons.
	Blocked map[string]string

	// Versions are the versions of all documents by name.
	Versions map[string]string

	// Totals are the sums of all users by day, such as `2026-12-17`.
	Totals map[string]cost.Micros
}

// CandidateHealth is the state of a model at an upstream.
type CandidateHealth struct {
	// SkippedUntil is set while the model is out, in Unix seconds.
	SkippedUntil int64 `json:"skippedUntil"`

	// Used is what counts of the quota right now.
	Used int64 `json:"used"`

	// Limit is what the gateway trusts right now.
	Limit int64 `json:"limit"`
}

// EvictionNone is the only rule for a full memory under which Redis keeps
// every key: it refuses writes instead of dropping something.
const EvictionNone = "noeviction"
