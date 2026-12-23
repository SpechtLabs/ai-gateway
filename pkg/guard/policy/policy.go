// Package policy lets Sigil policies decide about requests, about secrets in
// them, and about the tools of MCP servers. Go collects the facts and
// carries out the decision.
//
//	policy.go   the Engine that the gateway asks, and how it reloads
//	request.go  the kind GatewayRequest
//	secrets.go  the kind SecretFinding
//	tool.go     the kind GatewayTool, and which arguments a policy may see
//	set.go      compiles policies from a directory or a zip file
//	pack.go     turns a directory into a zip file
//	facts.go    which headers a policy may see
//	version.go  the host function older_than
//
// The policies lie in one directory per kind, because Sigil refuses a bundle
// that mixes kinds: `request/` with the policy `gateway.request`,
// `secrets/` with `gateway.secrets`, and `tool/` with `gateway.tool`. A
// missing directory means the default of its kind, which lets everything
// through.
//
// A policy sees who is asking, with which client, for which model or tool.
// It never sees a prompt or a secret. A policy about tools also sees the
// top-level arguments of a call, which no policy may write to a log.
package policy

import (
	"context"
	"sync/atomic"

	humane "github.com/sierrasoftworks/humane-errors-go"
)

// Decision is what a policy wants to happen.
type Decision string

// The decisions. Requests and tools can be denied, flagged and allowed, and
// secrets blocked, allowed, flagged and redacted.
const (
	// DecisionDeny refuses the request or the tool and shows the message.
	DecisionDeny Decision = "deny"

	// DecisionBlock refuses the request because of a secret.
	DecisionBlock Decision = "block"

	// DecisionAllow does nothing.
	DecisionAllow Decision = "allow"

	// DecisionFlag lets the request through and records the rest.
	DecisionFlag Decision = "flag"

	// DecisionRedact replaces the secret by a placeholder.
	DecisionRedact Decision = "redact"
)

// ReasonFailed is the reason of a verdict when the evaluation failed. No
// policy can use it.
const ReasonFailed = "evaluation_failed"

// Verdict is the decision of a policy.
type Verdict struct {
	// Decision is what to do.
	Decision Decision

	// Reason is a name from the kind, for reports.
	Reason string

	// Message is for the user. It is empty for decisions without one.
	Message string

	// Rule is the file and line that decided, such as
	// `request/main.sigil:5`. It is empty when no rule applied.
	Rule string
}

// Refuses reports whether the request must not be sent, or the tool not be
// shown or called.
func (verdict Verdict) Refuses() bool {
	return verdict.Decision == DecisionDeny || verdict.Decision == DecisionBlock
}

// Engine evaluates the current policies. They can be replaced at any time,
// and an evaluation that is running finishes with the ones it started with.
// It is safe for concurrent use.
type Engine struct {
	current atomic.Pointer[Set]
}

// New returns an engine without policies: it allows every request and every
// tool, and flags every secret.
func New() *Engine {
	engine := &Engine{}
	engine.current.Store(&Set{})

	return engine
}

// Load compiles the policies of a directory or zip file and then replaces
// the current ones. After an error the current ones stay.
func (engine *Engine) Load(path string) humane.Error {
	set, openErr := Open(path)
	if openErr != nil {
		return openErr
	}

	engine.Use(set)

	return nil
}

// Use replaces the current policies. Without a set, the defaults apply.
func (engine *Engine) Use(set *Set) {
	if set == nil {
		set = &Set{}
	}

	engine.current.Store(set)
}

// Version identifies the current policies. It is empty without any.
func (engine *Engine) Version() string {
	return engine.current.Load().Version()
}

// Request decides about a request, see Set.Request.
func (engine *Engine) Request(ctx context.Context, input RequestInput) (Verdict, humane.Error) {
	return engine.current.Load().Request(ctx, input)
}

// Secret decides about one secret, see Set.Secret.
func (engine *Engine) Secret(ctx context.Context, input SecretInput) (Verdict, humane.Error) {
	return engine.current.Load().Secret(ctx, input)
}

// Tool decides about one tool of an MCP server, see Set.Tool.
func (engine *Engine) Tool(ctx context.Context, input ToolInput) (Verdict, humane.Error) {
	return engine.current.Load().Tool(ctx, input)
}
