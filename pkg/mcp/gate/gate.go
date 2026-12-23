// Package gate decides which tools of an MCP server a person gets, for
// every list and every call. It asks nothing outside the process:
//
//   - a tool of a server with pinned tools has to be approved,
//   - the rules of the kind `GatewayTool` have to allow it,
//   - and its arguments are searched for secrets, which are on their way
//     to a third party.
package gate

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spechtlabs/go-otel-utils/otelzap"
	"go.uber.org/zap"

	"github.com/spechtlabs/ai-gateway/pkg/guard/policy"
	"github.com/spechtlabs/ai-gateway/pkg/guard/secret"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/catalog"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/endpoint"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// Rules are the policies. policy.Engine is one.
type Rules interface {
	// Tool decides about one tool, for a list or a call.
	Tool(ctx context.Context, input policy.ToolInput) (policy.Verdict, humane.Error)

	// Secret decides about one secret that was found.
	Secret(ctx context.Context, input policy.SecretInput) (policy.Verdict, humane.Error)
}

// Scanner finds secrets. secret.Scanner is one.
type Scanner interface {
	// Scan searches the texts of a JSON value.
	Scan(body []byte) secret.Result

	// Redact replaces findings of this very value by placeholders.
	Redact(body []byte, findings []secret.Finding) []byte
}

// Server is what the gate knows about one MCP server.
type Server struct {
	// Title is what people see instead of the key.
	Title string

	// Pinned is true for a server whose tools have to be approved.
	Pinned bool

	// Groups are the groups of servers it belongs to, and Auth how the
	// gateway signs in to it. Rules can name both.
	Groups []string
	Auth   string
}

// ReasonNotApproved is the reason of a call of a tool no administrator
// approved.
const ReasonNotApproved = "not_approved"

// ReasonSecret is the reason of a call whose arguments held a secret that
// the rules let through or took out.
const ReasonSecret = "secret_found" //nolint:hardcodedcreds // The name of a reason, not a credential.

// Gate decides about tools. It is safe for concurrent use.
type Gate struct {
	book    *catalog.Book
	rules   Rules
	servers map[string]Server
	scanner Scanner
	enforce bool
	logger  *otelzap.Logger
}

var _ endpoint.Tools = (*Gate)(nil)

// Option changes how a gate is built.
type Option func(*Gate)

// WithScanner searches the arguments of every call for secrets. With
// enforce, a secret the rules block stops the call and one they redact is
// taken out. Without it, findings are only logged.
func WithScanner(scanner Scanner, enforce bool) Option {
	return func(gate *Gate) { gate.scanner, gate.enforce = scanner, enforce }
}

// WithLogger sets where the gate logs.
func WithLogger(logger *otelzap.Logger) Option {
	return func(gate *Gate) { gate.logger = logger }
}

// New returns a gate over the approved tools and the rules.
func New(book *catalog.Book, rules Rules, servers map[string]Server, options ...Option) *Gate {
	gate := &Gate{book: book, rules: rules, servers: servers, logger: otelzap.New(zap.NewNop())}

	for _, option := range options {
		option(gate)
	}

	return gate
}

// List implements endpoint.Tools. A tool the rules deny is left out, so
// that nobody is offered what they can't call. If the rules can't be
// evaluated, the tool is left out as well.
func (gate *Gate) List(ctx context.Context, asking endpoint.Asking) []json.RawMessage {
	approved := gate.book.Tools(asking.Server)
	listed := make([]json.RawMessage, 0, len(approved))

	for _, tool := range approved {
		verdict, evaluateErr := gate.rules.Tool(ctx, gate.input(asking, toolOf(tool), policy.Call{Arguments: map[string]string{}, Listing: true}))
		if evaluateErr != nil {
			gate.logger.Ctx(ctx).Error("the policy about tools failed", zap.String("server", asking.Server), zap.String("tool", tool.Name), zap.Error(evaluateErr))

			continue
		}

		if !verdict.Refuses() {
			listed = append(listed, tool.Definition)
		}
	}

	return listed
}

// Call implements endpoint.Tools.
func (gate *Gate) Call(ctx context.Context, asking endpoint.Asking, name string, arguments json.RawMessage) endpoint.Verdict {
	server := gate.servers[asking.Server]

	// Of a server that passes its tools on as they are, nothing is known
	// about a tool but its name. It counts as one that may do anything.
	described := policy.Tool{Name: name, Destructive: true, OpenWorld: true}

	if server.Pinned {
		tool, approved := gate.book.Tool(asking.Server, name)
		if !approved {
			return refuse(ReasonNotApproved, "", fmt.Sprintf("The tool %q of %s isn't approved for use through the gateway. "+
				"An administrator approves the tools of a server one by one, and a tool that changed waits until somebody has read the change. "+
				"Ask an administrator of the gateway if you need it.", shown(name), gate.title(asking.Server)))
		}

		described = toolOf(tool)
	}

	verdict, evaluateErr := gate.rules.Tool(ctx, gate.input(asking, described, policy.Call{Arguments: policy.Arguments(arguments)}))

	switch {
	case evaluateErr != nil:
		gate.logger.Ctx(ctx).Error("the policy about tools failed", zap.String("server", asking.Server), zap.String("tool", name), zap.Error(evaluateErr))

		return refuse(policy.ReasonFailed, "", "The gateway could not check its rules for this tool, so the call was not made. Try again in a moment.")
	case verdict.Refuses():
		gate.note(ctx, asking, name, verdict)

		return refuse(verdict.Reason, verdict.Rule, messageOf(verdict, fmt.Sprintf("The gateway's rules don't allow you to call the tool %q of %s.", shown(name), gate.title(asking.Server))))
	}

	checked := gate.secrets(ctx, asking, name, arguments)

	// A flag of a rule is on the record unless the secrets decided more.
	if verdict.Decision == policy.DecisionFlag && checked.Decision == "" {
		checked.Decision, checked.Reason, checked.Rule = state.CallFlagged, verdict.Reason, verdict.Rule
	}

	return checked
}

// note logs a decision that an administrator wants to find again.
func (gate *Gate) note(ctx context.Context, asking endpoint.Asking, name string, verdict policy.Verdict) {
	gate.logger.Ctx(ctx).Info("mcp tool rule", zap.String("user", asking.Principal.ID), zap.String("server", asking.Server), zap.String("tool", name),
		zap.String("decision", string(verdict.Decision)), zap.String("reason", verdict.Reason), zap.String("rule", verdict.Rule))
}

// secrets searches the arguments for secrets, and does what the rules say
// about each one.
func (gate *Gate) secrets(ctx context.Context, asking endpoint.Asking, name string, arguments json.RawMessage) endpoint.Verdict {
	if gate.scanner == nil || len(arguments) == 0 {
		return endpoint.Verdict{}
	}

	var (
		redact    []secret.Finding
		decided   = map[string]policy.Verdict{}
		detectors = map[string]bool{}
	)

	for _, found := range gate.scanner.Scan(arguments).Findings {
		detectors[found.Detector] = true

		verdict, known := decided[found.Fingerprint]
		if !known {
			verdict = gate.decide(ctx, asking, found)
			decided[found.Fingerprint] = verdict

			// The fingerprint names the secret without giving it away.
			gate.logger.Ctx(ctx).Info("mcp tool secret", zap.String("user", asking.Principal.ID), zap.String("server", asking.Server), zap.String("tool", name),
				zap.String("detector", found.Detector), zap.String("fingerprint", found.Fingerprint), zap.String("decision", string(verdict.Decision)),
				zap.String("reason", verdict.Reason), zap.Bool("enforced", gate.enforce))
		}

		if !gate.enforce {
			continue
		}

		if verdict.Refuses() {
			refused := refuse(verdict.Reason, verdict.Rule, messageOf(verdict, fmt.Sprintf("The arguments for the tool %q contain something that looks like a secret (%s), so the call was not made. "+
				"Take it out of the arguments, and never pass a credential to a tool that doesn't need it.", shown(name), found.Detector)))
			refused.Secrets = []string{found.Detector}

			return refused
		}

		if verdict.Decision == policy.DecisionRedact {
			redact = append(redact, found)
		}
	}

	kinds := slices.Sorted(maps.Keys(detectors))

	switch {
	case len(redact) > 0:
		return endpoint.Verdict{Arguments: gate.scanner.Redact(arguments, redact), Decision: state.CallRedacted, Reason: ReasonSecret, Secrets: kinds}
	case len(kinds) > 0:
		// Found and let through: the rules say so, or nothing is enforced.
		return endpoint.Verdict{Decision: state.CallFlagged, Reason: ReasonSecret, Secrets: kinds}
	}

	return endpoint.Verdict{}
}

// decide asks the rules about one secret. Without an answer the secret
// stays here.
func (gate *Gate) decide(ctx context.Context, asking endpoint.Asking, found secret.Finding) policy.Verdict {
	verdict, evaluateErr := gate.rules.Secret(ctx, policy.SecretInput{
		User: userOf(asking), Client: clientOf(asking),
		Finding: policy.Finding{Detector: found.Detector, Fingerprint: found.Fingerprint, Field: "arguments"},
	})
	if evaluateErr != nil {
		gate.logger.Ctx(ctx).Error("the policy about secrets failed", zap.String("server", asking.Server), zap.Error(evaluateErr))

		return policy.Verdict{Decision: policy.DecisionBlock, Reason: policy.ReasonFailed, Message: "The gateway could not check a secret in the arguments of this call, so the call was not made."}
	}

	return verdict
}

func (gate *Gate) input(asking endpoint.Asking, tool policy.Tool, call policy.Call) policy.ToolInput {
	server := gate.servers[asking.Server]

	groups := server.Groups
	if groups == nil {
		groups = []string{}
	}

	return policy.ToolInput{
		User: userOf(asking), Client: clientOf(asking),
		Server: policy.Server{Name: asking.Server, Groups: groups, Auth: server.Auth},
		Tool:   tool, Call: call,
	}
}

func (gate *Gate) title(server string) string {
	if title := gate.servers[server].Title; title != "" {
		return title
	}

	return server
}

func userOf(asking endpoint.Asking) policy.User {
	groups := asking.Principal.Groups
	if groups == nil {
		groups = []string{}
	}

	return policy.User{ID: asking.Principal.ID, Issuer: asking.Principal.Issuer, Groups: groups}
}

func clientOf(asking endpoint.Asking) policy.Client {
	return policy.Client{Name: asking.Client.Name, Version: asking.Client.Version, Entrypoint: asking.Client.Entrypoint}
}

func toolOf(tool catalog.Tool) policy.Tool {
	return policy.Tool{Name: tool.Name, ReadOnly: tool.ReadOnly, Destructive: tool.Destructive, Idempotent: tool.Idempotent, OpenWorld: tool.OpenWorld}
}

func refuse(reason, rule, text string) endpoint.Verdict {
	return endpoint.Verdict{Refused: true, Refusal: text, Decision: state.CallDenied, Reason: reason, Rule: rule}
}

// messageOf is the rule's own message, or the gateway's if it has none.
func messageOf(verdict policy.Verdict, otherwise string) string {
	if verdict.Message != "" {
		return verdict.Message
	}

	return otherwise
}

// shown makes a name a client sent safe to repeat to a model.
func shown(name string) string {
	const longest = 128

	text := []rune(name)
	if len(text) > longest {
		text = text[:longest]
	}

	for index, sign := range text {
		if sign < ' ' || sign == 0x7f {
			text[index] = '?'
		}
	}

	return string(text)
}
