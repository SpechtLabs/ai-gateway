package policy

import (
	"bytes"
	"encoding/json"

	"github.com/spechtlabs/sigil/pkg/policy"
)

// maxArgumentLength bounds the values of arguments a policy sees.
const maxArgumentLength = 4096

// ToolInput is what a policy about tools sees. It is evaluated for every
// tool of a list, and again when a tool is called.
type ToolInput struct {
	// User is who is asking.
	User User `policy:"user"`

	// Client is the program that is asking.
	Client Client `policy:"client"`

	// Server is the MCP server the tool belongs to.
	Server Server `policy:"server"`

	// Tool is the tool, as an admin approved it.
	Tool Tool `policy:"tool"`

	// Call is the call, or the list that is being filtered.
	Call Call `policy:"call"`
}

// Server is a configured MCP server.
type Server struct {
	// Name is the configured name, such as `github`.
	Name string `policy:"name"`

	// Groups are the configured server groups it belongs to.
	Groups []string `policy:"groups"`

	// Auth is how the gateway signs in to it, as configured: `none`,
	// `service` for one credential that everyone shares, or `user`.
	Auth string `policy:"auth"`
}

// Tool is one tool of a server. The booleans are the server's own claims
// from the tool's annotations. Whoever fills them applies the protocol's
// defaults for a tool that makes none: it isn't read-only, and so it is
// destructive and reaches beyond its server.
type Tool struct {
	// Name is the tool's name at its server, without the server's prefix.
	Name string `policy:"name"`

	// ReadOnly says that the tool changes nothing.
	ReadOnly bool `policy:"read_only"`

	// Destructive says that the tool can delete or overwrite.
	Destructive bool `policy:"destructive"`

	// Idempotent says that calling it twice does no more than once.
	Idempotent bool `policy:"idempotent"`

	// OpenWorld says that the tool reaches beyond its server, such as a
	// web search.
	OpenWorld bool `policy:"open_world"`
}

// Call is one call of a tool.
type Call struct {
	// Arguments are the top-level arguments as text, see Arguments. They
	// are empty while a list is filtered.
	Arguments map[string]string `policy:"arguments"`

	// Listing is true while a list of tools is filtered. A rule that reads
	// an argument then sees none, so it should name `not call.listing`
	// where a missing argument would otherwise decide.
	Listing bool `policy:"listing"`
}

// DenyToolData is what comes with a deny of a tool.
type DenyToolData struct {
	// Message tells the user, and the model, why the tool can't be called.
	Message string `policy:"message"`
}

// FlagToolData is what comes with a flag of a tool.
type FlagToolData struct {
	// Message is what a deny would have said.
	Message string `policy:"message"`
}

// toolReasons are the reasons of both decisions, most important first: when
// several rules apply, the first reason wins. They go from what stops
// everything to what stops the least.
var toolReasons = []string{
	"client_too_old", "server_not_allowed", "tool_not_allowed", "argument_not_allowed",
	"destructive", "write_access", "open_world", "not_allowed",
}

var (
	denyTool  = policy.NewDecision[DenyToolData]("deny", toolReasons...)
	flagTool  = policy.NewDecision[FlagToolData]("flag", toolReasons...)
	allowTool = policy.NewDecision[policy.None]("allow", "no_rule_matched")
)

// GatewayTool is the kind of policies about the tools of MCP servers. It
// never changes after the start. Commands link it into the Sigil CLI.
var GatewayTool = policy.NewKind[ToolInput]("GatewayTool",
	policy.WithVersion(1),
	policy.WithDecisions(denyTool, flagTool, allowTool),
	policy.WithReasonPrecedence(reasons(denyTool)...),
	policy.WithReasonPrecedence(reasons(flagTool)...),
	policy.WithDefault(allowTool.Reason("no_rule_matched")),
	policy.WithFunc("older_than", olderThan),
	policy.WithRecoverHostPanics(),
)

// Arguments returns the arguments of a call as a policy may see them: the
// top-level strings, numbers and booleans of a JSON object, as text. A
// number stays as the client wrote it, and a boolean is `true` or `false`.
// Objects, lists and nulls are left out, and so is everything when the
// arguments are not an object. Long values are cut off.
func Arguments(arguments []byte) map[string]string {
	var fields map[string]json.RawMessage

	// Arguments that can't be read have no fields. The server refuses them.
	if decodeErr := json.Unmarshal(arguments, &fields); decodeErr != nil {
		return map[string]string{}
	}

	visible := make(map[string]string, len(fields))

	for name, value := range fields {
		if text, isScalar := scalarText(value); isScalar {
			visible[name] = text[:min(len(text), maxArgumentLength)]
		}
	}

	return visible
}

// scalarText returns a JSON string, number or boolean as text.
func scalarText(value json.RawMessage) (string, bool) {
	value = bytes.TrimSpace(value)
	if len(value) == 0 {
		return "", false
	}

	switch value[0] {
	case '{', '[', 'n':
		return "", false
	case '"':
		var text string

		decodeErr := json.Unmarshal(value, &text)

		return text, decodeErr == nil
	default:
		return string(value), true
	}
}
