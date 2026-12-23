package state

import (
	"context"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
)

// What the gateway decided about a tool call.
const (
	// CallAllowed is a call that went to its server as it came.
	CallAllowed = "allowed"

	// CallFlagged is a call that went on, and that a rule wanted noted.
	CallFlagged = "flagged"

	// CallRedacted is a call that went on without a secret that was in
	// its arguments.
	CallRedacted = "redacted"

	// CallDenied is a call the gateway refused: the tool isn't approved,
	// a rule denies it, or its arguments held a secret.
	CallDenied = "denied"
)

// ToolCall is the record of one call of a tool of an MCP server. It holds
// names, codes and sizes. The arguments and the result are content, and
// are not in it.
type ToolCall struct {
	// ID names the call.
	ID string `json:"id"`

	// At is when the call arrived.
	At time.Time `json:"at"`

	// User is who called.
	User string `json:"user"`

	// Client and ClientVersion are the program that called, as far as its
	// headers say.
	Client        string `json:"client,omitempty"`
	ClientVersion string `json:"clientVersion,omitempty"`

	// Session is the session of a client of an older revision of the
	// protocol. The current revision has none.
	Session string `json:"session,omitempty"`

	// Revision is the revision of the protocol the client spoke.
	Revision string `json:"revision,omitempty"`

	// Server is the key of the MCP server, and Tool the name of the tool.
	Server string `json:"server"`
	Tool   string `json:"tool"`

	// Decision is `allowed`, `flagged`, `redacted` or `denied`.
	Decision string `json:"decision"`

	// Reason is the code of the rule or check that decided, and Rule the
	// file and line of that rule. Both are empty for a call nothing
	// objected to.
	Reason string `json:"reason,omitempty"`
	Rule   string `json:"rule,omitempty"`

	// Secrets are the kinds of secrets found in the arguments.
	Secrets []string `json:"secrets,omitempty"`

	// Status is the HTTP status the client got. A call the gateway
	// refuses has 200, because the refusal is a tool result.
	Status int `json:"status"`

	// DurationMillis is how long the call took, up to the end of its
	// answer.
	DurationMillis int64 `json:"durationMillis"`

	// ArgumentBytes is the size of the arguments.
	ArgumentBytes int `json:"argumentBytes"`
}

// KeptCall is a tool call that waits in Redis for a worker.
type KeptCall struct {
	// ID is the entry in Redis, for ForgetCalls.
	ID string

	// Call is what a replica handed over.
	Call ToolCall
}

// Calls takes the records of tool calls from the replicas, which have no
// database, to the workers.
type Calls interface {
	// KeepCall hands a record over. Redis holds a bounded number, and the
	// oldest go first when no worker takes them.
	KeepCall(ctx context.Context, call ToolCall) humane.Error

	// WaitingCalls returns up to count entries, the oldest first, and
	// leaves them there.
	WaitingCalls(ctx context.Context, count int64) ([]KeptCall, humane.Error)

	// ForgetCalls removes entries a worker has stored.
	ForgetCalls(ctx context.Context, identifiers []string) humane.Error
}
