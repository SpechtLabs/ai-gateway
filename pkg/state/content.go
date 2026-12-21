package state

import (
	"context"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
)

// Body is one body of a request as it was on the wire.
type Body struct {
	// Format is the API format: `messages`, `responses` or `chat`.
	Format string `json:"format"`

	// Text is the JSON text. When Truncated is set, its texts are cut and
	// marked, and it is still JSON where that was possible.
	Text string `json:"body"`

	// Truncated is set when only a part was kept.
	Truncated bool `json:"truncated,omitempty"`

	// Bytes is the size of the whole body.
	Bytes int `json:"bytes,omitempty"`

	// Headers are the headers that came with it, without credentials and
	// without what a proxy added.
	Headers map[string][]string `json:"headers,omitempty"`
}

// Content is what a request carried. It exists only where the operator
// turned `store.content` on.
type Content struct {
	// RequestID is the request it belongs to.
	RequestID string `json:"requestId"`

	// StartedAt is when the gateway received the request.
	StartedAt time.Time `json:"startedAt"`

	// User is the ID of the caller.
	User string `json:"user"`

	// Sealed holds the three bodies, encrypted, on their way through Redis
	// and in Postgres. Sent, Forwarded and Answer are empty while it is
	// set. pkg/envelope/locker seals and opens it.
	Sealed string `json:"sealed,omitempty"`

	// Sent is the request as the client sent it.
	Sent Body `json:"sent"`

	// Forwarded is the request as the provider got it, where the gateway
	// translated or changed it.
	Forwarded *Body `json:"forwarded,omitempty"`

	// Answer is the answer as the client got it. A stream is put together
	// into its final message.
	Answer *Body `json:"answer,omitempty"`
}

// Kept is content that waits in Redis for a worker.
type Kept struct {
	// ID is the entry in Redis, for Forget.
	ID string

	// Content is what a replica handed over.
	Content Content
}

// Contents takes content from the replicas, which have no database, to the
// workers.
type Contents interface {
	// Keep hands content over. Redis holds a bounded number of entries, and
	// the oldest go first when no worker takes them.
	Keep(ctx context.Context, content Content) humane.Error

	// Waiting returns up to count entries, the oldest first, and leaves
	// them there.
	Waiting(ctx context.Context, count int64) ([]Kept, humane.Error)

	// Forget removes entries a worker has stored.
	Forget(ctx context.Context, identifiers []string) humane.Error
}
