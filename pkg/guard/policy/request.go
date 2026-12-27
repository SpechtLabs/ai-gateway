package policy

import (
	"strings"

	"github.com/spechtlabs/sigil/pkg/policy"

	"github.com/spechtlabs/ai-gateway/pkg/identity"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
)

// A change to a kind that policies can notice needs a higher version, and a
// new export: `go test ./pkg/guard/policy -update`.

// RequestInput is what a request policy sees.
type RequestInput struct {
	// User is who is asking.
	User User `policy:"user"`

	// Client is the program that is asking.
	Client Client `policy:"client"`

	// Setup is the tool that configured the client, if it says so.
	Setup Setup `policy:"setup"`

	// Model is the model that was asked for.
	Model Model `policy:"model"`

	// Request is everything else about the request.
	Request Request `policy:"request"`

	// MCP is which MCP servers the client has, as far as the request
	// shows it.
	MCP MCP `policy:"mcp"`
}

// MCP are the MCP servers behind the tools of a request. The names are
// the client's own: a rule on them finds servers people set up without a
// second thought, and doesn't stop someone who names a server after an
// approved one.
type MCP struct {
	// Servers are all of them, sorted.
	Servers []string `policy:"servers"`

	// Unapproved are those that don't go through the gateway: a name
	// that is no key of `mcp.servers`, or a server the provider is asked
	// to connect to at another address than the gateway's.
	Unapproved []string `policy:"unapproved"`
}

// User is a signed-in person or a machine.
type User struct {
	// ID identifies the user for good, as `issuer:user`.
	ID string `policy:"id"`

	// Name is the sign-in name of a person, in lower case. It is empty for
	// a machine, and it can change.
	Name string `policy:"name"`

	// Issuer is the configured name of the issuer.
	Issuer string `policy:"issuer"`

	// Groups come from the token and the configuration.
	Groups []string `policy:"groups"`
}

// Client is the program behind a request. All of it is the program's own
// claim.
type Client struct {
	// Name is the program, such as `claude-code` or `codex`.
	Name string `policy:"name"`

	// Version is empty when unknown. Compare it with older_than.
	Version string `policy:"version"`

	// Entrypoint is how it was started, such as `cli` or `vscode`.
	Entrypoint string `policy:"entrypoint"`
}

// Setup is the tool that configured the client.
type Setup struct {
	// Tool is its name, or empty.
	Tool string `policy:"tool"`

	// Version is empty when unknown.
	Version string `policy:"version"`
}

// Model is the model of a request.
type Model struct {
	// Name is the real name, after aliases and automatic choice.
	Name string `policy:"name"`

	// Requested is the name the client sent.
	Requested string `policy:"requested"`

	// Groups are the configured model groups it belongs to.
	Groups []string `policy:"groups"`
}

// Request holds the remaining facts.
type Request struct {
	// Format is the API format.
	Format protocol.Format `policy:"format"`

	// Models are all models the request names, also advisors and fallbacks.
	Models []string `policy:"models"`

	// Headers has names in lower case and no credentials, see Headers.
	Headers map[string]string `policy:"headers"`
}

// DenyData is what comes with a deny.
type DenyData struct {
	// Message tells the user what to do.
	Message string `policy:"message"`
}

// FlagData is what comes with a flag.
type FlagData struct {
	// Message is what a deny would have said.
	Message string `policy:"message"`
}

// requestReasons are the reasons of both decisions, most important first:
// when several rules apply, the first reason wins.
var requestReasons = []string{
	"client_blocked", "client_too_old", "setup_too_old", "not_configured",
	"model_not_allowed", "mcp_not_approved", "header_blocked", "not_allowed",
}

var (
	deny         = policy.NewDecision[DenyData]("deny", requestReasons...)
	flagRequest  = policy.NewDecision[FlagData]("flag", requestReasons...)
	allowRequest = policy.NewDecision[policy.None]("allow", "no_rule_matched")
)

// GatewayRequest is the kind of policies about requests. It never changes
// after the start. Commands link it into the Sigil CLI.
var GatewayRequest = policy.NewKind[RequestInput]("GatewayRequest",
	policy.WithVersion(1),
	policy.WithEnum(protocol.FormatMessages, protocol.FormatResponses, protocol.FormatChat, protocol.FormatSystemOne),
	policy.WithDecisions(deny, flagRequest, allowRequest),
	policy.WithReasonPrecedence(reasons(deny)...),
	policy.WithReasonPrecedence(reasons(flagRequest)...),
	policy.WithDefault(allowRequest.Reason("no_rule_matched")),
	policy.WithFunc("older_than", olderThan),
	policy.WithRecoverHostPanics(),
)

// ranked is a decision with reasons.
type ranked interface {
	Reasons() []string
	Reason(name string) policy.Outcome
}

// reasons returns the reasons of a decision in the order of declaration.
func reasons(decision ranked) []policy.Outcome {
	names := decision.Reasons()
	outcomes := make([]policy.Outcome, 0, len(names))

	for _, name := range names {
		outcomes = append(outcomes, decision.Reason(name))
	}

	return outcomes
}

// UserOf returns a caller as policies see them.
func UserOf(principal identity.Principal) User {
	return User{ID: principal.ID, Name: strings.ToLower(principal.Name), Issuer: principal.Issuer, Groups: principal.Groups}
}
