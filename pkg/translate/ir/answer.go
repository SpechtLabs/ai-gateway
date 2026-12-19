package ir

import "strings"

// Stop is why the model stopped.
type Stop string

// The reasons.
const (
	// StopEnd is a finished answer.
	StopEnd Stop = "end"

	// StopTool means that the model waits for tool results.
	StopTool Stop = "tool"

	// StopLimit means that the answer was cut off.
	StopLimit Stop = "limit"

	// StopContext means that the context window is full.
	StopContext Stop = "context"

	// StopSequence means that one of the client's stop texts came up.
	StopSequence Stop = "sequence"

	// StopRefusal means that the model or a filter declined.
	StopRefusal Stop = "refusal"

	// StopPause means that the provider interrupted a long turn. The client
	// sends the answer back to continue.
	StopPause Stop = "pause"
)

// Usage counts tokens. The input counts don't overlap.
type Usage struct {
	// Input is the input that no cache was involved in.
	Input int64

	// CacheRead is the input that came from the cache.
	CacheRead int64

	// CacheWrite is the input that was written to the cache.
	CacheWrite int64

	// Output is the whole output, reasoning included.
	Output int64

	// Reasoning is the part of the output that was reasoning.
	Reasoning int64
}

// TotalInput is the input as OpenAI counts it.
func (usage Usage) TotalInput() int64 {
	return usage.Input + usage.CacheRead + usage.CacheWrite
}

// FromTotal splits an input count that includes the cached tokens.
func FromTotal(input, cacheRead, cacheWrite, output, reasoning int64) Usage {
	return Usage{
		Input: max(0, input-cacheRead-cacheWrite), CacheRead: cacheRead, CacheWrite: cacheWrite,
		Output: output, Reasoning: reasoning,
	}
}

// Ending is how an answer ended.
type Ending struct {
	// Stop is the reason.
	Stop Stop

	// Sequence is the stop text that came up.
	Sequence string

	// Explanation says why the model declined, if the provider told.
	Explanation string

	// Usage is the final count.
	Usage Usage
}

// Answer is a complete answer.
type Answer struct {
	// ID is the provider's ID.
	ID string

	// Model is the model as the provider names it.
	Model string

	// Blocks are the parts in order.
	Blocks []Block

	// Ending is how the answer ended.
	Ending Ending
}

// AnswerID turns a provider's ID into one with the client's prefix.
func AnswerID(prefix, id string) string {
	if end := strings.IndexAny(id, "_-"); end >= 0 {
		id = id[end+1:]
	}

	if id == "" {
		id = "unknown"
	}

	return prefix + id
}

// Failure is an error of the provider.
type Failure struct {
	// Kind is the gateway's name for the error.
	Kind FailureKind

	// Message is the provider's text.
	Message string
}

// FailureKind is a class of errors that clients react to differently.
type FailureKind string

// The classes.
const (
	// FailureRequest is a mistake in the request.
	FailureRequest FailureKind = "request"

	// FailureContext means that the conversation is too long. Clients shorten
	// it and try again.
	FailureContext FailureKind = "context"

	// FailureRate is a rate limit.
	FailureRate FailureKind = "rate"

	// FailureQuota is a spend limit or an empty account.
	FailureQuota FailureKind = "quota"

	// FailureOverloaded means that the provider is busy.
	FailureOverloaded FailureKind = "overloaded"

	// FailureLogin is a missing or wrong credential.
	FailureLogin FailureKind = "login"

	// FailurePermission is a missing permission.
	FailurePermission FailureKind = "permission"

	// FailureNotFound is an unknown model or path.
	FailureNotFound FailureKind = "not_found"

	// FailureTooLarge is a request body that is too large.
	FailureTooLarge FailureKind = "too_large"

	// FailureTimeout means that the provider took too long.
	FailureTimeout FailureKind = "timeout"

	// FailureServer is everything else.
	FailureServer FailureKind = "server"
)

// KindOfStatus is the class of an HTTP status.
func KindOfStatus(status int) FailureKind {
	kinds := map[int]FailureKind{
		400: FailureRequest, 401: FailureLogin, 402: FailureQuota, 403: FailurePermission, 404: FailureNotFound,
		408: FailureTimeout, 409: FailureRequest, 413: FailureTooLarge, 422: FailureRequest, 429: FailureRate,
		503: FailureOverloaded, 504: FailureTimeout, 529: FailureOverloaded,
	}

	if kind, known := kinds[status]; known {
		return kind
	}

	return FailureServer
}

// EventKind is the kind of a stream event.
type EventKind string

// The events. Blocks never overlap: one closes before the next one opens.
const (
	// EventStart comes first and carries the ID, the model and the first usage.
	EventStart EventKind = "start"

	// EventOpen starts a block. It has the kind, and for calls the tool.
	EventOpen EventKind = "open"

	// EventDelta adds text to the open block. For calls it is input, for
	// reasoning it is summary.
	EventDelta EventKind = "delta"

	// EventClose ends the open block and carries all of it.
	EventClose EventKind = "close"

	// EventPing keeps the connection open.
	EventPing EventKind = "ping"

	// EventFinish is the end of a complete answer.
	EventFinish EventKind = "finish"

	// EventFail is the end of a broken one.
	EventFail EventKind = "fail"
)

// Event is a step of a stream.
type Event struct {
	// Kind is the kind of event.
	Kind EventKind

	// ID belongs to the start.
	ID string

	// Model belongs to the start.
	Model string

	// Text belongs to deltas.
	Text string

	// Block belongs to the start and the end of a block.
	Block Block

	// Ending belongs to the end. The start only uses its usage.
	Ending Ending

	// Failure belongs to a broken answer.
	Failure Failure
}

// Text is the message, or a general one if the provider gave none.
func (failure Failure) Text() string {
	if failure.Message != "" {
		return failure.Message
	}

	return "The model provider reported an error without a message."
}
