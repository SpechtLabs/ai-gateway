package v1alpha1

import "time"

// DecisionReason is why the gateway did something with a request.
type DecisionReason struct {
	// Code names the reason for programs. A code never changes its meaning.
	Code string `json:"code"`

	// Sentence says it to a person, with the numbers it was decided on.
	Sentence string `json:"sentence"`
}

// DecisionCandidate is a provider the model of a request could have run at.
type DecisionCandidate struct {
	// Upstream is the provider.
	Upstream string `json:"upstream"`

	// RunsAs is the name the model has there. It is missing for a provider
	// that was ruled out before the request started.
	RunsAs string `json:"runsAs,omitempty"`

	// Outcome is `called` for a provider that got at least one call,
	// `skipped` for one that was ruled out, and `unused` for one that was
	// never needed.
	Outcome string `json:"outcome"`

	// Reason says why.
	Reason *DecisionReason `json:"reason,omitempty"`
}

// DecisionAttempt is one call to a provider, with what followed it.
type DecisionAttempt struct {
	// Upstream is the provider that was called.
	Upstream string `json:"upstream"`

	// ModelID is the name of the model the provider received.
	ModelID string `json:"modelId,omitempty"`

	// Endpoint is the API of the provider, where it has more than one.
	Endpoint string `json:"endpoint,omitempty"`

	// Format is the format the request was sent in.
	Format string `json:"format,omitempty"`

	// Status is what the provider answered with, or 0 if it didn't.
	Status int `json:"status"`

	// Error is how the call failed: `rate_limit`, `server_error`,
	// `timeout`, `auth`, or `stream` for an answer that broke off.
	Error string `json:"error,omitempty"`

	// FirstByteMillis is the time until the provider began to answer.
	FirstByteMillis int64 `json:"firstByteMillis,omitempty"`

	// DurationMillis is the time until the call ended.
	DurationMillis int64 `json:"durationMillis"`

	// ProviderRequestID is the ID the provider gave the call.
	ProviderRequestID string `json:"providerRequestId,omitempty"`

	// Next says why another call followed, or why none did after a failure.
	Next *DecisionReason `json:"next,omitempty"`
}

// DecisionBudget is what a request took from one budget.
type DecisionBudget struct {
	// Name is the budget.
	Name string `json:"name"`

	// ReservedMicros was held back when the request started, in millionths
	// of a US dollar.
	ReservedMicros int64 `json:"reservedMicros"`

	// SettledMicros was charged when it ended.
	SettledMicros int64 `json:"settledMicros"`
}

// Decision says why a request went where it went.
type Decision struct {
	// RequestedModel is the name the program sent.
	RequestedModel string `json:"requestedModel"`

	// Model is the model behind it.
	Model string `json:"model"`

	// Renamed says how the name became the model. It is missing when the
	// program sent the model's own name.
	Renamed *DecisionReason `json:"renamed,omitempty"`

	// Allowed says what let the person use the model.
	Allowed *DecisionReason `json:"allowed,omitempty"`

	// Routed says which rule gave the providers and their order. It is
	// missing when no rule routes the model, and for a request from
	// before the gateway kept this.
	Routed *DecisionReason `json:"routed,omitempty"`

	// Candidates are the providers of the model in the order of its route.
	// The list is empty for a request from before the gateway kept this.
	Candidates []DecisionCandidate `json:"candidates"`

	// Attempts are the calls to providers in order.
	Attempts []DecisionAttempt `json:"attempts"`

	// Changes are what the gateway changed about the request or the answer.
	Changes []DecisionReason `json:"changes,omitempty"`

	// Budgets are the budgets the request was held against.
	Budgets []DecisionBudget `json:"budgets,omitempty"`

	// Refused says why the gateway refused the request, where it did. A request that was refused before it started has no usage event, and this with `status` and `error` is what is known of it.
	Refused *DecisionReason `json:"refused,omitempty"`

	// Status is the HTTP status of a request that was refused before it started.
	Status int `json:"status,omitempty"`

	// Error is the code of the error such a request got.
	Error string `json:"error,omitempty"`

	// ZeroRetention is set when a rule said that nobody may store the request. Only providers proven to keep nothing could serve it, and the gateway stored nothing of it either.
	ZeroRetention bool `json:"zeroRetention,omitempty"`
}

// RefusedRequest is a request the gateway refused before it started.
type RefusedRequest struct {
	// RequestID is the ID the client got with the error, in `X-Aigw-Request-Id`. `/usage/events/{id}/decision` says more about it.
	RequestID string `json:"requestId"`

	// At is when the request arrived.
	At time.Time `json:"at"`

	// User is the ID of the caller.
	User string `json:"user"`

	// UserName is their name, where the gateway knows one.
	UserName string `json:"userName,omitempty"`

	// Endpoint is the path that was called.
	Endpoint string `json:"endpoint,omitempty"`

	// RequestedModel is the name the program sent.
	RequestedModel string `json:"requestedModel,omitempty"`

	// Model is the model behind it, where the gateway got that far.
	Model string `json:"model,omitempty"`

	// Status is the HTTP status of the answer.
	Status int `json:"status"`

	// Error is the code of the error.
	Error string `json:"error"`

	// Reason says why, as a code and a sentence.
	Reason DecisionReason `json:"reason"`

	// More counts the refusals of the same person that followed this one in the same minute and are not in the list. The gateway records six of a person in a minute at each replica and counts the rest.
	More int `json:"more,omitempty"`
}

// RefusedRequestList is a page of refused requests.
type RefusedRequestList struct {
	// Items are the newest first.
	Items []RefusedRequest `json:"items"`

	// NextPage is empty at the end.
	NextPage string `json:"nextPage,omitempty"`

	// NotListed counts the refusals in the whole time asked for that are not in the list, on any page: the sum of every `more`.
	NotListed int64 `json:"notListed"`
}

// StoredBody is one body of a request as it was on the wire.
type StoredBody struct {
	// Format is the API format: `messages`, `responses` or `chat`.
	Format string `json:"format"`

	// Body is the JSON text. With the setting `redacted` it has no secrets and no personal data. When `truncated` is set, its texts are cut and end with `[CUT]`, and it is still JSON unless it was none or its fields alone were too long.
	Body string `json:"body"`

	// Truncated is set when the gateway kept only a part.
	Truncated bool `json:"truncated,omitempty"`

	// Bytes is the size of the whole body, where it was cut.
	Bytes int `json:"bytes,omitempty"`

	// Headers are the headers that came with it, without credentials.
	Headers map[string][]string `json:"headers,omitempty"`
}

// StoredContent is what a request carried. Every read of it is written to
// the audit log.
type StoredContent struct {
	// Sent is the request as the program sent it.
	Sent StoredBody `json:"sent"`

	// Forwarded is the request as the provider got it, where the gateway
	// translated or changed it.
	Forwarded *StoredBody `json:"forwarded,omitempty"`

	// Answer is the answer as the program got it. A stream is put together
	// into its final message.
	Answer *StoredBody `json:"answer,omitempty"`
}

// ContentStorage says that the gateway keeps prompts and answers.
type ContentStorage struct {
	// RetentionHours is how long they are kept.
	RetentionHours int `json:"retentionHours"`

	// Readers is how many people the gateway knows who may read them.
	Readers int `json:"readers"`
}
