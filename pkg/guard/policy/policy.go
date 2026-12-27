// Package policy lets Sigil policies decide about requests, about secrets in
// them, and about the tools of MCP servers. Go collects the facts and
// carries out the decision.
//
//	policy.go   the Engine that the gateway asks, and how it reloads
//	request.go  the kind GatewayRequest
//	secrets.go  the kind SecretFinding
//	tool.go     the kind GatewayTool, and which arguments a policy may see
//	access.go   the kind GatewayAccess: who may use which models and servers
//	model.go    the kind GatewayModel: where a model runs, and names that
//	            stand for another model
//	translation.go  the kind GatewayTranslation: which formats reach an upstream
//	server.go   the kind GatewayServerRoute: what an MCP server gets
//	budget.go   the kind GatewayBudget: the limits of people
//	set.go      compiles policies from a directory or a zip file
//	pack.go     turns a directory into a zip file
//	facts.go    which headers a policy may see
//	version.go  the host function older_than
//
// The policies lie in one tree in any layout. The header of a file says which
// kind it is for, and every policy of a kind that no other policy invokes
// takes part, so a new file counts by being there. A kind without policies
// has its default: requests and tools are allowed, secrets are flagged,
// nobody has access to a model or a server, no model has a route, and no
// format reaches an upstream.
//
// A policy sees who is asking, with which client, for which model or tool.
// It never sees a prompt or a secret. A policy about tools also sees the
// top-level arguments of a call, which no policy may write to a log.
package policy

import (
	"context"
	"io/fs"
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
// the current ones. Each kind compiles on its own: when one doesn't, its
// current policies stay, the other kinds are replaced, and the error says
// what is wrong. If there are no current policies of the broken kind,
// nothing is replaced.
func (engine *Engine) Load(path string) humane.Error {
	files, openErr := open(path)
	if openErr != nil {
		return openErr
	}

	return engine.load(files)
}

// LoadPacked is Load for a zip file in memory, as replicas get it.
func (engine *Engine) LoadPacked(packed []byte) humane.Error {
	files, zipErr := unzip(packed)
	if zipErr != nil {
		return zipErr
	}

	return engine.load(files)
}

// Follow returns LoadPacked for whoever remembers which version of the
// policies a replica has. A tree of which one kind doesn't compile counts
// as loaded when the engine took the rest of it: `kept` is told what is
// wrong, and the result is no error. Otherwise the replica would believe
// that it still has the version before, and skip that version when it is
// published again. The result is an error when the engine took nothing.
func (engine *Engine) Follow(kept func(problem humane.Error)) func(packed []byte) humane.Error {
	return func(packed []byte) humane.Error {
		files, zipErr := unzip(packed)
		if zipErr != nil {
			return zipErr
		}

		taken, problem := engine.take(files)
		if !taken {
			return problem
		}

		if problem != nil && kept != nil {
			kept(problem)
		}

		return nil
	}
}

func (engine *Engine) load(files fs.FS) humane.Error {
	_, problem := engine.take(files)

	return problem
}

// take replaces the current policies and reports whether it did. With a
// kind that doesn't compile there is a problem either way.
func (engine *Engine) take(files fs.FS) (bool, humane.Error) {
	set, failed, compileErr := compile(files)
	if compileErr != nil {
		return false, compileErr
	}

	if len(failed) == 0 {
		engine.Use(set)

		return true, nil
	}

	taken := set.keep(engine.current.Load(), failed)
	if taken {
		engine.Use(set)
	}

	return taken, failed[0].problem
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

// Current returns the current policies. They never change, so a caller that
// asks several questions about one request asks the same version each time.
func (engine *Engine) Current() *Set {
	return engine.current.Load()
}
