// Package v1alpha1 defines the gateway's own API: usage, sessions, budgets
// and administration. Amounts of money are whole numbers of millionths of a
// US dollar, in fields that end in Micros.
package v1alpha1

import "time"

// Usage counts tokens. The fields don't overlap.
type Usage struct {
	// Input is new input.
	Input int64 `json:"input"`

	// Output includes reasoning.
	Output int64 `json:"output"`

	// CacheRead is input read from a cache.
	CacheRead int64 `json:"cacheRead"`

	// CacheWrite is input written to a cache for five minutes.
	CacheWrite int64 `json:"cacheWrite"`

	// CacheWrite1h is input written to a cache for an hour.
	CacheWrite1h int64 `json:"cacheWrite1h"`
}

// UsageEvent is one request. It never holds prompts or answers.
type UsageEvent struct {
	// Cursor orders events by when they were stored.
	Cursor int64 `json:"cursor"`

	// RequestID is unique. A later event with the same one replaces it.
	RequestID string `json:"requestId"`

	// StartedAt is when the request arrived.
	StartedAt time.Time `json:"startedAt"`

	// User is the caller's ID.
	User string `json:"user"`

	// UserName is for display.
	UserName string `json:"userName,omitempty"`

	// Groups are the caller's groups at that time.
	Groups []string `json:"groups,omitempty"`

	// Client is the program.
	Client string `json:"client,omitempty"`

	// ClientVersion is its version.
	ClientVersion string `json:"clientVersion,omitempty"`

	// Session groups the requests of a conversation.
	Session string `json:"session,omitempty"`

	// Agent is the subagent within the session, if the client says so.
	Agent string `json:"agent,omitempty"`

	// AgentName is what the program calls the subagent or its kind, such as `review`. Most programs send none.
	AgentName string `json:"agentName,omitempty"`

	// AgentParent is the agent that started this subagent, as that one's `agent`. It is empty for a subagent of the main agent, and where the program doesn't say.
	AgentParent string `json:"agentParent,omitempty"`

	// Content says whether the gateway keeps what this request carried: `readable` when the caller may open it, `restricted` when it is kept but not for them. It is missing when nothing is kept.
	Content string `json:"content,omitempty"`

	// ContentNotKept says why nothing is kept of this request on a gateway that keeps content: `policy` when a rule of zero data retention forbade it, `expired` when `store.keepContent` has passed, `pending` when the request is so new that a worker may still be storing it. It is missing when content is kept, when the gateway keeps none at all, and when the gateway can't tell: the setting was off then, or the content was lost on its way.
	ContentNotKept string `json:"contentNotKept,omitempty"`

	// Endpoint is the API that was called.
	Endpoint string `json:"endpoint"`

	// RequestedModel is the name the client sent.
	RequestedModel string `json:"requestedModel"`

	// Model is the model behind it.
	Model string `json:"model"`

	// Upstream is where it ran.
	Upstream string `json:"upstream"`

	// Retention is what the upstream was proven to keep.
	Retention string `json:"retention"`

	// Status is the HTTP status the client received.
	Status int `json:"status"`

	// Error is a short code of what went wrong, such as `upstream_timeout`.
	Error string `json:"error,omitempty"`

	// Side says whose failure it was: `provider`, `gateway`, `rule` or
	// `request`. It is missing for a request that worked, and for requests
	// from before the gateway recorded it.
	Side string `json:"side,omitempty"`

	// FirstByteMillis is the time until the provider answered.
	FirstByteMillis int64 `json:"firstByteMillis"`

	// DurationMillis is the time until the last byte.
	DurationMillis int64 `json:"durationMillis"`

	// Attempts counts the calls to providers.
	Attempts int `json:"attempts"`

	// Tags are the tags the program put on the request, in the headers
	// `X-Aigw-Tags` or `X-Litellm-Tags`.
	Tags []string `json:"tags,omitempty"`

	// Tried lists the calls to providers in order.
	Tried []Attempt `json:"tried,omitempty"`

	// Usage counts the tokens.
	Usage Usage `json:"usage"`

	// CostMicros is what was charged.
	CostMicros int64 `json:"costMicros"`

	// Kind is `final`, `partial` or `estimated`.
	Kind string `json:"kind"`

	// Findings lists what policies and secret detection reported.
	Findings []Finding `json:"findings,omitempty"`
}

// The values of UsageEvent.ContentNotKept.
const (
	// NotKeptPolicy is a request under a rule of zero data retention.
	NotKeptPolicy = "policy"

	// NotKeptExpired is content whose time has ended.
	NotKeptExpired = "expired"

	// NotKeptPending is a request so new that a worker may still be
	// storing its content.
	NotKeptPending = "pending"
)

// Finding is a decision of a policy.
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

// UsageEventList is a page of events.
type UsageEventList struct {
	// Items are in the order of their cursors.
	Items []UsageEvent `json:"items"`

	// NextCursor continues after this page. Poll with it again later.
	NextCursor int64 `json:"nextCursor"`
}

// UsageSummaryRow is a total.
type UsageSummaryRow struct {
	// Key holds the value of every dimension that was grouped by.
	Key map[string]string `json:"key"`

	// Requests counts them.
	Requests int64 `json:"requests"`

	// Errors counts requests with a status of 400 or more.
	Errors int64 `json:"errors"`

	// UpstreamErrors counts the failed requests that a provider failed,
	// and not the gateway or the client. They are part of Errors.
	UpstreamErrors int64 `json:"upstreamErrors"`

	// Failovers counts the requests that needed more than one provider.
	Failovers int64 `json:"failovers"`

	// Usage counts the tokens.
	Usage Usage `json:"usage"`

	// CostMicros is the total.
	CostMicros int64 `json:"costMicros"`

	// DurationMillis adds up the time until the last byte of every
	// request. Divide it by Requests for the average.
	DurationMillis int64 `json:"durationMillis"`

	// FirstByteMillis adds up the time until the provider answered.
	FirstByteMillis int64 `json:"firstByteMillis"`
}

// UsageSummary groups usage.
type UsageSummary struct {
	// From and To bound the time. To is not included.
	From time.Time `json:"from"`

	// To is the end.
	To time.Time `json:"to"`

	// GroupBy lists the dimensions: user, group, model, upstream, client,
	// session, day or hour.
	GroupBy []string `json:"groupBy"`

	// Others is set when `top` cut the list: so many values of the first
	// dimension are added up in the rows whose key for it is empty.
	Others int `json:"others,omitempty"`

	// Items are the rows, most expensive first; by time when day or hour is the
	// first dimension.
	Items []UsageSummaryRow `json:"items"`
}

// Session is a conversation.
type Session struct {
	// ID is the session's key.
	ID string `json:"id"`

	// User is the caller's ID.
	User string `json:"user"`

	// UserName is for display.
	UserName string `json:"userName,omitempty"`

	// Client is the program.
	Client string `json:"client,omitempty"`

	// Models lists what it used.
	Models []string `json:"models"`

	// StartedAt is the first request.
	StartedAt time.Time `json:"startedAt"`

	// EndedAt is the end of the last request.
	EndedAt time.Time `json:"endedAt"`

	// Requests counts them.
	Requests int64 `json:"requests"`

	// Errors counts requests with a status of 400 or more.
	Errors int64 `json:"errors"`

	// Usage counts the tokens.
	Usage Usage `json:"usage"`

	// CostMicros is the total.
	CostMicros int64 `json:"costMicros"`
}

// SessionList is a page of sessions.
type SessionList struct {
	// Items are the newest first, unless sorted by cost.
	Items []Session `json:"items"`

	// Total adds up every session the question matches, not only this
	// page. It comes with the first page.
	Total *SessionTotal `json:"total,omitempty"`

	// NextPage is empty at the end.
	NextPage string `json:"nextPage,omitempty"`
}

// SessionTotal adds up sessions.
type SessionTotal struct {
	// Sessions counts them.
	Sessions int64 `json:"sessions"`

	// Requests counts their requests.
	Requests int64 `json:"requests"`

	// Errors counts the failed ones.
	Errors int64 `json:"errors"`

	// CostMicros is what they cost together.
	CostMicros int64 `json:"costMicros"`
}

// SessionDetail is a session with its requests.
type SessionDetail struct {
	Session

	// Events are in the order they started.
	Events []UsageEvent `json:"events"`
}
