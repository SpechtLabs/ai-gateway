package endpoint

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/spechtlabs/ai-gateway/pkg/id"
	"github.com/spechtlabs/ai-gateway/pkg/identity"
	"github.com/spechtlabs/ai-gateway/pkg/identity/client"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/limit"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/rpc"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// toolsLifetime is how long a client of the modern revision may keep a
// tool list, in milliseconds. A tool that was taken away in the meantime
// is refused when it is called, so the list may be a minute old.
const toolsLifetime = 60_000

const (
	// resultComplete says that a result of the modern revision is whole.
	resultComplete = "complete"

	// scopePrivate says that a result is for the person who asked: what
	// somebody may use depends on who they are.
	scopePrivate = "private"

	fieldTools        = "tools"
	fieldCapabilities = "capabilities"
)

// Asking is who wants something from a server's tools.
type Asking struct {
	// Principal is the person.
	Principal identity.Principal

	// Client is the program that asks, as far as its headers say.
	Client client.Info

	// Server is the key of the MCP server.
	Server string
}

// Tools decides which tools of a server a person gets. It never asks
// anything outside the process: it runs for every list and every call.
type Tools interface {
	// List returns the definitions of the server's tools the person may
	// see, in a fixed order. It is asked for servers with pinned tools.
	List(ctx context.Context, asking Asking) []json.RawMessage

	// Call decides about one call, with the tool's name and its
	// arguments as the client sent them.
	Call(ctx context.Context, asking Asking, name string, arguments json.RawMessage) Verdict
}

// Verdict is what Tools says about one call.
type Verdict struct {
	// Refused is true for a call that doesn't go on, and Refusal is the
	// text the model gets instead of an answer.
	Refused bool
	Refusal string

	// Arguments are the arguments the server gets in place of the
	// client's, if something was taken out of them. Nil leaves them.
	Arguments json.RawMessage

	// Decision is what the record of the call says: one of the decisions
	// of state.ToolCall. Empty counts as allowed.
	Decision string

	// Reason is the code of what decided, and Rule the file and line of
	// the rule that did.
	Reason string
	Rule   string

	// Secrets are the kinds of secrets found in the arguments.
	Secrets []string
}

// Calls keeps a record of every call of a tool. journal.Recorder is one.
type Calls interface {
	// Record takes a record and returns at once.
	Record(ctx context.Context, call state.ToolCall)
}

// WithCalls keeps a record of every call of a tool.
func WithCalls(calls Calls) Option {
	return func(handler *Handler) { handler.calls = calls }
}

// trail is what a call leaves for its record on its way through.
type trail struct {
	tool      string
	arguments int
	verdict   Verdict
}

// record hands the record of a tool call over, once it is answered.
func (handler *Handler) record(request *http.Request, passing exchange, status int, started time.Time) {
	if handler.calls == nil || passing.message.Method != rpc.MethodToolsCall {
		return
	}

	left, asked := passing.trail, client.Detect(request.Header)

	decision := left.verdict.Decision
	if decision == "" {
		decision = state.CallAllowed
	}

	handler.calls.Record(request.Context(), state.ToolCall{
		ID: id.New(), At: started.UTC(), User: passing.principal.ID, Client: asked.Name, ClientVersion: asked.Version,
		Session: passing.era.session, Revision: passing.era.version, Server: passing.key, Tool: left.tool,
		Decision: decision, Reason: left.verdict.Reason, Rule: left.verdict.Rule, Secrets: left.verdict.Secrets,
		Status: status, DurationMillis: handler.clock().Sub(started).Milliseconds(), ArgumentBytes: left.arguments,
	})
}

// Limits bounds how often a person calls the tools of a server.
// limit.Limiter is one.
type Limits interface {
	// Call counts one call and says whether it is within the limit.
	Call(ctx context.Context, user, server string) limit.Verdict
}

// WithLimits bounds how often a person calls the tools of a server.
func WithLimits(limits Limits) Option {
	return func(handler *Handler) { handler.limits = limits }
}

// limited counts a call and answers it if the person is over the limit
// of the server. The answer is a tool result with an error and HTTP 200,
// as for every call the gateway refuses: the model reads how long to
// wait, and the client keeps the server.
func (handler *Handler) limited(writer http.ResponseWriter, request *http.Request, passing exchange) bool {
	if handler.limits == nil {
		return false
	}

	verdict := handler.limits.Call(request.Context(), passing.principal.ID, passing.key)
	if !verdict.Over {
		return false
	}

	name := passing.server.Title
	if name == "" {
		name = passing.key
	}

	seconds := max(1, int(verdict.Wait.Round(time.Second)/time.Second))
	text := fmt.Sprintf("You called tools of %s more than %d times within a minute, which is the most this gateway lets one person do. "+
		"Wait %d seconds before the next call. Nothing is wrong with the server or your sign-in.", name, verdict.Limit, seconds)

	passing.trail.verdict = Verdict{Refused: true, Refusal: text, Decision: state.CallDenied, Reason: limit.Reason}

	encoded, _ := json.Marshal(toolResult(passing, text, true))
	write(writer, http.StatusOK, rpc.Result(passing.message.ID, encoded))

	return true
}

// WithTools sets what decides about tools. Without it every server passes
// its tools on as they are.
func WithTools(tools Tools) Option {
	return func(handler *Handler) { handler.tools = tools }
}

// listTools answers `tools/list` for a server with pinned tools. The
// server isn't asked: the list is what was approved, so it costs nothing,
// is the same on every turn, and is there while the server is down or the
// person hasn't connected yet.
func (handler *Handler) listTools(writer http.ResponseWriter, request *http.Request, passing exchange) int {
	definitions := handler.tools.List(request.Context(), asking(request, passing))
	if definitions == nil {
		definitions = []json.RawMessage{}
	}

	result := map[string]any{fieldTools: definitions}

	if passing.era.modern {
		// What a person may use depends on who they are.
		result["resultType"], result["ttlMs"], result["cacheScope"] = resultComplete, toolsLifetime, scopePrivate
	}

	// Raw JSON that was checked when it was pinned always encodes.
	encoded, _ := json.Marshal(result)
	write(writer, http.StatusOK, rpc.Result(passing.message.ID, encoded))

	return http.StatusOK
}

// callTool passes a call on if the tool is one the person may call. One
// that isn't is answered as a tool result with an error, and with HTTP
// 200: the model and the person read why, and the client keeps the
// server.
func (handler *Handler) callTool(writer http.ResponseWriter, request *http.Request, passing exchange) int {
	var params struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}

	// Params that are no object name no tool, which no server has.
	_ = json.Unmarshal(passing.message.Params, &params)

	verdict := handler.tools.Call(request.Context(), asking(request, passing), params.Name, params.Arguments)
	passing.trail.verdict = verdict

	switch {
	case verdict.Refused:
	case verdict.Arguments == nil:
		return handler.forward(writer, request, passing)
	default:
		return handler.forward(writer, request, withArguments(passing, verdict.Arguments))
	}

	encoded, _ := json.Marshal(toolResult(passing, verdict.Refusal, true))
	write(writer, http.StatusOK, rpc.Result(passing.message.ID, encoded))

	return http.StatusOK
}

func asking(request *http.Request, passing exchange) Asking {
	return Asking{Principal: passing.principal, Client: client.Detect(request.Header), Server: passing.key}
}

// withArguments returns the exchange with other arguments in its call.
// Everything else of the message stays as the client sent it.
func withArguments(passing exchange, arguments json.RawMessage) exchange {
	var params map[string]json.RawMessage

	// Params that are no object have no arguments to replace.
	_ = json.Unmarshal(passing.message.Params, &params)

	if params == nil {
		return passing
	}

	params["arguments"] = arguments
	passing.message.Params, _ = json.Marshal(params)
	passing.body, _ = json.Marshal(passing.message)

	return passing
}

// toolResult is the answer to a tool call that the gateway gives itself:
// one text, for the model.
func toolResult(passing exchange, text string, isError bool) map[string]any {
	result := map[string]any{"content": []any{map[string]any{"type": "text", "text": text}}, "isError": isError}
	if passing.era.modern {
		result["resultType"] = resultComplete
	}

	return result
}

// nameOf starts the trail of a message: the tool it names, and how large
// its arguments are.
func nameOf(message rpc.Message) *trail {
	if message.Method != rpc.MethodToolsCall {
		return &trail{}
	}

	var params struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}

	// Params that are no object name no tool.
	_ = json.Unmarshal(message.Params, &params)

	return &trail{tool: params.Name, arguments: len(params.Arguments)}
}
