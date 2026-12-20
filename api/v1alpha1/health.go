package v1alpha1

import "time"

// The sides a failed request can be on.
const (
	// SideProvider is a provider that didn't answer, answered with its own
	// error, was too busy, or broke off in the middle of an answer.
	SideProvider = "provider"

	// SideGateway is the gateway itself: an error inside it, or its own
	// login at a provider was refused.
	SideGateway = "gateway"

	// SideRule is the gateway saying no as it was set up to.
	SideRule = "rule"

	// SideRequest is a request no provider accepts, or a client that left.
	SideRequest = "request"
)

// Attempt is one call to a provider within a request.
type Attempt struct {
	// Upstream is the provider that was called.
	Upstream string `json:"upstream"`

	// Kind is how the call failed: `rate_limit`, `server_error`, `timeout`,
	// `auth`, or `stream` for an answer that broke off. It is missing when
	// the provider answered.
	Kind string `json:"kind,omitempty"`

	// Status is what the provider answered with, when it did.
	Status int `json:"status,omitempty"`

	// Millis is the time until the first byte, or until the call failed.
	Millis int64 `json:"millis"`
}

// HealthReport says how the providers did over a span of time.
type HealthReport struct {
	// From is the first moment, rounded down to a step.
	From time.Time `json:"from"`

	// To is not included.
	To time.Time `json:"to"`

	// StepSeconds is the length of a bucket. Buckets start at multiples of
	// it since the Unix epoch.
	StepSeconds int64 `json:"stepSeconds"`

	// Buckets holds one entry for each step and provider that had traffic,
	// oldest first.
	Buckets []HealthBucket `json:"buckets"`

	// Failovers counts the requests that called more than one provider,
	// most frequent first.
	Failovers []Failover `json:"failovers"`

	// Breaks lists the times a model was taken out at a provider, newest
	// first, including the ones still open.
	Breaks []Break `json:"breaks"`

	// Refusals counts the requests the gateway refused before they
	// started, by error code, most frequent first. These are counts only:
	// such a request leaves no usage event, so there is nothing to list.
	Refusals []Refusal `json:"refusals"`
}

// Refusal counts the requests that were refused with one error code before
// they started.
type Refusal struct {
	// Code is the error code the clients got, as in the header
	// `X-Aigw-Error`.
	Code string `json:"code"`

	// Side says whose the refusal is: `rule`, `request` or `gateway`.
	Side string `json:"side"`

	// Count is how many there were.
	Count int64 `json:"count"`
}

// HealthBucket is one step of one provider.
type HealthBucket struct {
	// Start is the beginning of the step.
	Start time.Time `json:"start"`

	// Upstream is the provider. It is empty for requests the gateway ended
	// before it called one.
	Upstream string `json:"upstream"`

	// Requests counts the requests that ended here: answered here, or
	// failed here as the last provider tried.
	Requests int64 `json:"requests"`

	// Failed counts those of them with a status of 400 or more, by side.
	Failed SideCounts `json:"failed"`

	// Refused counts the requests the gateway refused before they started,
	// by side. It is only filled in the bucket without an upstream. Unlike
	// every other number here, these have no usage events behind them and
	// are not part of Requests: a search for them finds nothing.
	Refused SideCounts `json:"refused"`

	// Attempts counts the calls to this provider, including the ones
	// another provider made up for.
	Attempts int64 `json:"attempts"`

	// FailedAttempts counts the calls that failed, by kind.
	FailedAttempts KindCounts `json:"failedAttempts"`

	// Rescued counts failed calls whose request was answered after all,
	// here or elsewhere.
	Rescued int64 `json:"rescued"`

	// FirstByteP50Millis is the median wait for the first byte of the calls
	// that were answered, 0 without any. It is read from counts in slots of
	// fixed width, so it is exact to about a fifth of its value.
	FirstByteP50Millis int64 `json:"firstByteP50Millis"`

	// FirstByteP95Millis is the wait that 19 of 20 answered calls stayed
	// under.
	FirstByteP95Millis int64 `json:"firstByteP95Millis"`
}

// SideCounts counts failed requests by whose failure it was.
type SideCounts struct {
	// Provider counts the failures of providers.
	Provider int64 `json:"provider"`

	// Gateway counts the gateway's own failures.
	Gateway int64 `json:"gateway"`

	// Rule counts the requests the gateway refused as it was set up to.
	Rule int64 `json:"rule"`

	// Request counts the requests no provider accepts, and clients that
	// left.
	Request int64 `json:"request"`
}

// KindCounts counts failed calls to a provider by kind.
type KindCounts struct {
	// RateLimit counts the calls the provider was too busy for.
	RateLimit int64 `json:"rate_limit,omitempty"`

	// ServerError counts errors inside the provider and broken connections.
	ServerError int64 `json:"server_error,omitempty"`

	// Timeout counts the calls without a first byte in time.
	Timeout int64 `json:"timeout,omitempty"`

	// Auth counts the calls where the gateway's login was refused.
	Auth int64 `json:"auth,omitempty"`

	// Stream counts the answers that began and then broke off.
	Stream int64 `json:"stream,omitempty"`
}

// Failover counts requests of a model that went from one provider to
// another for the same reason.
type Failover struct {
	// Model is the configured name.
	Model string `json:"model"`

	// From is the provider that failed first.
	From string `json:"from"`

	// To is the provider that answered. It is empty when none did.
	To string `json:"to"`

	// Kind is how the first provider failed.
	Kind string `json:"kind"`

	// Requests counts them.
	Requests int64 `json:"requests"`

	// LostMillis adds up the time spent on calls that failed. Divide it by
	// Requests for the average.
	LostMillis int64 `json:"lostMillis"`
}

// Break is one time the circuit breaker took a model out at a provider.
type Break struct {
	// Upstream is the provider.
	Upstream string `json:"upstream"`

	// Model is the configured name of the request that tripped it.
	Model string `json:"model"`

	// OpenedAt is when the model was taken out. A model that is taken out
	// again before a request was answered there stays in the same break.
	OpenedAt time.Time `json:"openedAt"`

	// ClosedAt is when a request was answered there again, which is what
	// ends a break. It is missing until then: after Until the gateway
	// sends requests there again, and the first of them shows whether the
	// provider is back.
	ClosedAt *time.Time `json:"closedAt,omitempty"`

	// Until is how long the gateway sends nothing there. It can be in the
	// past while ClosedAt is missing: then nobody has asked for the model
	// since, or the first request is still running.
	Until time.Time `json:"until"`

	// Kind is the kind of failure that opened it.
	Kind string `json:"kind"`

	// Failures is how many calls failed in a row before the model was
	// taken out, added up over the times that happened in this break.
	Failures int64 `json:"failures"`

	// LastStatus is the HTTP status of the last failed call, when there was
	// an answer.
	LastStatus int `json:"lastStatus,omitempty"`

	// LastMessage is what the provider said, shortened and without secrets.
	LastMessage string `json:"lastMessage,omitempty"`

	// LastRequestID is a request that failed this way, to look up.
	LastRequestID string `json:"lastRequestId,omitempty"`
}
