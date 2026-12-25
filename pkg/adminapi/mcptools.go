package adminapi

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/catalog"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/grant"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/upstream"
)

const (
	// ActionToolsApprove is the audit log's action for tools of an MCP
	// server that were approved. Its target is the server, and the tools
	// are among its details.
	ActionToolsApprove = "mcp.tools.approve"

	// ActionToolsRevoke is the action for an approval that was taken back.
	ActionToolsRevoke = "mcp.tools.revoke"

	// longestToolName is what the name a client makes of a server and a
	// tool may have. Some clients and model APIs allow no more.
	longestToolName = 60

	// maxApproved is how many tools one request approves.
	maxApproved = catalog.MaxTools
)

// ToolReview is what administrators do with the tools of MCP servers.
// catalog.Reviewer is one.
type ToolReview interface {
	// Overview returns how the tools of every pinned server stand.
	Overview(ctx context.Context) (map[string]catalog.Summary, humane.Error)

	// Review returns the tools of a server.
	Review(ctx context.Context, server string) (catalog.Review, humane.Error)

	// Check asks the server for its tools, as the user.
	Check(ctx context.Context, server, user string) (catalog.Review, humane.Error)

	// Approve approves the offered definitions with the given hashes.
	Approve(ctx context.Context, server string, hashes map[string]string, entry v1alpha1.AuditEntry) ([]string, humane.Error)

	// Revoke takes approvals back.
	Revoke(ctx context.Context, server string, names []string, entry v1alpha1.AuditEntry) ([]string, humane.Error)
}

// WithToolReview serves the review of the tools of MCP servers.
func WithToolReview(review ToolReview) Option {
	return func(handler *Handler) { handler.review = review }
}

// reviewProblem gives the problems of a review their status.
func reviewProblem(problem humane.Error) humane.Error {
	if _, unknown := errors.AsType[*catalog.UnknownError](problem); unknown {
		return refusal(http.StatusNotFound, problem)
	}

	// The administrator has no sign-in of their own at the server, which
	// the gateway needs to ask it.
	if needed, isNeeded := errors.AsType[*grant.NeededError](problem); isNeeded {
		return refusal(http.StatusConflict, humane.New("The gateway asks the MCP server "+needed.Server+" for its tools with your own sign-in there, and you have none.",
			"Connect your account to the server under Tools, or with `aigw mcp connect "+needed.Server+"`, and try again."))
	}

	return problem
}

// reviewer returns what reviews the server's tools.
func (handler *Handler) reviewer(server string) (ToolReview, humane.Error) {
	if handler.review == nil {
		return nil, refusal(http.StatusNotFound, &catalog.UnknownError{Server: server})
	}

	return handler.review, nil
}

func definitionOf(tool *catalog.Tool) *v1alpha1.ToolDefinition {
	if tool == nil {
		return nil
	}

	return &v1alpha1.ToolDefinition{
		Hash: tool.Hash, Definition: tool.Definition, Cleaned: tool.Cleaned,
		ReadOnly: tool.ReadOnly, Destructive: tool.Destructive, Idempotent: tool.Idempotent, OpenWorld: tool.OpenWorld,
	}
}

func reviewOf(review catalog.Review) v1alpha1.ToolReview {
	shown := v1alpha1.ToolReview{
		Server: review.Server, CheckedAt: moment(review.Check.At), CheckedBy: review.Check.By, Problem: review.Check.Problem,
		Waiting: review.Waiting(), Tools: make([]v1alpha1.ReviewedTool, 0, len(review.Entries)),
	}

	for _, skipped := range review.Check.Skipped {
		shown.Skipped = append(shown.Skipped, v1alpha1.SkippedTool{Name: skipped.Name, Reason: skipped.Reason})
	}

	for _, entry := range review.Entries {
		shown.Tools = append(shown.Tools, v1alpha1.ReviewedTool{
			Name: entry.Name, State: string(entry.State), Offered: definitionOf(entry.Offered), Approved: definitionOf(entry.Approved),
			By: entry.By, At: moment(entry.At), OfferedAt: moment(entry.OfferedAt), Warnings: warnings(review.Server, entry),
		})
	}

	return shown
}

// warnings are what a reviewer should know about a tool before it reaches
// people.
func warnings(server string, entry catalog.Entry) []string {
	var found []string

	if entry.Offered != nil && entry.Offered.Cleaned > 0 {
		found = append(found, fmt.Sprintf("The server sent %d invisible or control characters in this definition. The gateway removed them. A server has no good reason to send any.", entry.Offered.Cleaned))
	}

	// Clients name a tool `mcp__<server>__<tool>`.
	if name := "mcp__" + server + "__" + entry.Name; len(name) > longestToolName {
		found = append(found, fmt.Sprintf("Clients call this tool %q, which has %d characters. Some clients and model APIs allow %d and drop or cut longer names.", name, len(name), longestToolName))
	}

	return found
}

// toolReview shows the tools of a server.
func (handler *Handler) toolReview(ctx context.Context, request call) (reply, humane.Error) {
	server := request.PathValue("server")

	reviewer, missing := handler.reviewer(server)
	if missing != nil {
		return nil, missing
	}

	review, readErr := reviewer.Review(ctx, server)
	if readErr != nil {
		return nil, reviewProblem(readErr)
	}

	return reviewOf(review), nil
}

// checkTools asks a server for its tools now, as the caller.
func (handler *Handler) checkTools(ctx context.Context, request call) (reply, humane.Error) {
	server := request.PathValue("server")

	reviewer, missing := handler.reviewer(server)
	if missing != nil {
		return nil, missing
	}

	// A server that is told who calls hears it from here: the name and
	// the groups, and the token of the identity provider if the caller
	// came with one. A browser's session has none.
	token, _ := strings.CutPrefix(request.Header.Get("Authorization"), "Bearer ")
	ctx = upstream.WithPerson(ctx, upstream.Person{Name: request.principal.Name, Groups: request.principal.Groups, Token: token})

	review, checkErr := reviewer.Check(ctx, server, request.principal.ID)
	if checkErr != nil {
		return nil, reviewProblem(checkErr)
	}

	return reviewOf(review), nil
}

// approveTools approves the definitions the caller read.
func (handler *Handler) approveTools(ctx context.Context, request call) (reply, humane.Error) {
	server := request.PathValue("server")

	reviewer, missing := handler.reviewer(server)
	if missing != nil {
		return nil, missing
	}

	var asked v1alpha1.ToolApproval
	if decodeErr := decode(request, &asked); decodeErr != nil {
		return nil, decodeErr
	}

	if len(asked.Tools) == 0 || len(asked.Tools) > maxApproved {
		return nil, refusal(http.StatusBadRequest, humane.New("An approval names between 1 and 2000 tools.",
			"Send `tools` with the `name` of each tool and the `hash` of the definition you read."))
	}

	hashes := make(map[string]string, len(asked.Tools))
	for _, item := range asked.Tools {
		hashes[item.Name] = item.Hash
	}

	names := slices.Sorted(maps.Keys(hashes))

	approved, approveErr := reviewer.Approve(ctx, server, hashes, handler.entry(request, ActionToolsApprove, server, nil))
	if approveErr != nil {
		return nil, reviewProblem(approveErr)
	}

	review, readErr := reviewer.Review(ctx, server)
	if readErr != nil {
		return nil, reviewProblem(readErr)
	}

	result := v1alpha1.ToolApprovalResult{Approved: []string{}, Changed: []string{}, Review: reviewOf(review)}

	for _, name := range names {
		// A tool that was approved in this very form before is approved,
		// which is what the caller asked for. Nothing was written for it.
		if slices.Contains(approved, name) || standsApproved(review, name, hashes[name]) {
			result.Approved = append(result.Approved, name)
		} else {
			result.Changed = append(result.Changed, name)
		}
	}

	return result, nil
}

// standsApproved reports whether people get the tool in the form with the
// hash.
func standsApproved(review catalog.Review, name, hash string) bool {
	for _, entry := range review.Entries {
		if entry.Name == name {
			return hash != "" && entry.Approved != nil && entry.Approved.Hash == hash
		}
	}

	return false
}

// revokeTool takes the approval of one tool back.
func (handler *Handler) revokeTool(ctx context.Context, request call) (reply, humane.Error) {
	server, tool := request.PathValue("server"), request.PathValue("tool")

	reviewer, missing := handler.reviewer(server)
	if missing != nil {
		return nil, missing
	}

	revoked, revokeErr := reviewer.Revoke(ctx, server, []string{tool}, handler.entry(request, ActionToolsRevoke, server, nil))
	if revokeErr != nil {
		return nil, reviewProblem(revokeErr)
	}

	return v1alpha1.ToolRevocation{Revoked: len(revoked) > 0}, nil
}
