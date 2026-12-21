package state

import (
	"context"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
)

// Denial is a request the gateway refused before it started. Such a
// request has no usage event, because it cost nothing, so this is all that
// is kept of it: who asked for what, and why not. It holds nothing of the
// prompt.
type Denial struct {
	// RequestID is the ID the client got with the error.
	RequestID string `json:"requestId"`

	// At is when the request arrived.
	At time.Time `json:"at"`

	// User is the ID of the caller.
	User string `json:"user"`

	// Endpoint is the path that was called.
	Endpoint string `json:"endpoint,omitempty"`

	// RequestedModel is the name the client sent, and Model the model
	// behind it where that is known.
	RequestedModel string `json:"requestedModel,omitempty"`
	Model          string `json:"model,omitempty"`

	// Status is the HTTP status of the answer, and Error its code.
	Status int    `json:"status"`
	Error  string `json:"error,omitempty"`

	// More counts the refusals of the same person that followed this one
	// in the same minute at the same replica and got no record, because a
	// replica records only a few of each person. The replica hands the
	// record over a second time with it, once the minute is over.
	More int `json:"more,omitempty"`

	// Trace says why, in Refused, and what was known by then.
	Trace Trace `json:"trace"`
}

// KeptDenial is a refusal that waits in Redis for a worker.
type KeptDenial struct {
	// ID is the entry in Redis, for ForgetDenials.
	ID string

	// Denial is what a replica handed over.
	Denial Denial
}

// Denials takes refusals from the replicas, which have no database, to the
// workers.
type Denials interface {
	// KeepDenial hands a refusal over. Redis holds a bounded number, and
	// the oldest go first when no worker takes them.
	KeepDenial(ctx context.Context, denial Denial) humane.Error

	// WaitingDenials returns up to count entries, the oldest first, and
	// leaves them there.
	WaitingDenials(ctx context.Context, count int64) ([]KeptDenial, humane.Error)

	// ForgetDenials removes entries a worker has stored.
	ForgetDenials(ctx context.Context, identifiers []string) humane.Error
}
