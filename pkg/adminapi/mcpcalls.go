package adminapi

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/guard/policy"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/gate"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/limit"
	"github.com/spechtlabs/ai-gateway/pkg/state"
	"github.com/spechtlabs/ai-gateway/pkg/store"
)

// toolCalls lists calls of MCP tools: a person's own, or everybody's for
// the roles that see everything.
func (handler *Handler) toolCalls(ctx context.Context, request call) (reply, humane.Error) {
	parameters := request.URL.Query()
	asked := store.CallFilter{
		User: parameters.Get("user"), Server: parameters.Get("server"), Tool: parameters.Get("tool"),
		Decision: parameters.Get("decision"), Session: parameters.Get("session"), Page: parameters.Get("page"),
	}

	switch {
	case request.seesAll():
	case asked.User != "" && asked.User != request.principal.ID:
		return nil, refusal(http.StatusForbidden, humane.New("You can only see your own tool calls.", "Leave out `user`, or ask an admin for the viewer role."))
	default:
		asked.User = request.principal.ID
	}

	decisions := []string{state.CallAllowed, state.CallFlagged, state.CallRedacted, state.CallDenied}
	if asked.Decision != "" && !slices.Contains(decisions, asked.Decision) {
		return nil, badRequest(fmt.Sprintf("There is no decision %q.", asked.Decision), "Use `allowed`, `flagged`, `redacted` or `denied`, or leave `decision` out.")
	}

	from, to, timeErr := between(parameters)
	if timeErr != nil {
		return nil, timeErr
	}

	asked.From, asked.To = from, to

	page, readErr := handler.store.Calls(ctx, asked)
	if readErr != nil {
		return nil, readErr
	}

	list := v1alpha1.ToolCallList{Items: make([]v1alpha1.ToolCall, 0, len(page.Items)), NextPage: page.NextPage}

	for _, made := range page.Items {
		list.Items = append(list.Items, v1alpha1.ToolCall{
			ID: made.ID, At: made.At, User: made.User, UserName: made.UserName, Client: made.Client, ClientVersion: made.ClientVersion,
			Session: made.Session, Revision: made.Revision, Server: made.Server, Tool: made.Tool, Decision: made.Decision,
			Reason: made.Reason, Rule: made.Rule, Why: whyOf(made.ToolCall), Secrets: made.Secrets, Status: made.Status,
			DurationMillis: made.DurationMillis, ArgumentBytes: made.ArgumentBytes,
		})
	}

	return list, nil
}

// whyOf says in a sentence what decided about a call. A call nothing
// objected to gets none.
// The reasons of the combined address, as pkg/mcp/endpoint writes them.
const (
	reasonNoSuchTool = "no_such_tool"
	reasonServerOff  = "server_off"
)

func whyOf(made state.ToolCall) string {
	found := ""
	if len(made.Secrets) > 0 {
		found = "The arguments held something that looks like a secret (" + strings.Join(made.Secrets, ", ") + ")"
	}

	switch {
	case made.Decision == state.CallAllowed || made.Decision == "":
		return ""
	case made.Reason == gate.ReasonNotApproved:
		return "No administrator approved this tool."
	case made.Reason == limit.Reason:
		return "The person had used up the calls of this server that one person has in a minute."
	case made.Reason == reasonNoSuchTool:
		return "No server the person can use has a tool of that name."
	case made.Reason == reasonServerOff:
		return "An administrator had switched the tool's server off."
	case made.Reason == policy.ReasonFailed:
		return "The gateway could not evaluate its rules, so it refused."
	case found != "" && made.Decision == state.CallRedacted:
		return found + ". The gateway took it out, and the call went on without it."
	case found != "" && made.Decision == state.CallFlagged:
		return found + ". The call went on with it."
	case found != "":
		return found + ", so the call was not made."
	case made.Rule != "":
		return fmt.Sprintf("The rule at %s %s it, with the reason %q.", made.Rule, verbOf(made.Decision), made.Reason)
	case made.Reason != "":
		return fmt.Sprintf("A rule %s it, with the reason %q.", verbOf(made.Decision), made.Reason)
	}

	return ""
}

func verbOf(decision string) string {
	if decision == state.CallDenied {
		return "denied"
	}

	return "noted"
}
