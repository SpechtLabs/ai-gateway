package adminapi

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"go.uber.org/zap"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/identity"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/catalog"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/connect"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/portal"
)

// ActionToolDisconnect is the audit log's action for a person who removed
// their sign-in at an MCP server. Its target is the server.
const ActionToolDisconnect = "mcp.disconnect"

// What people get of a server's tools, as the API names it.
const (
	toolsPinned = "pinned"
	toolsOpen   = "open"
)

// ToolServers is what a person sees and does with the MCP servers.
// portal.Portal is one.
type ToolServers interface {
	// Servers returns the servers a person may use.
	Servers(ctx context.Context, principal identity.Principal) ([]portal.Entry, humane.Error)

	// Connect returns the address of a server's consent page.
	Connect(ctx context.Context, principal identity.Principal, key string) (string, humane.Error)

	// Disconnect removes a person's sign-in at a server.
	Disconnect(ctx context.Context, principal identity.Principal, key string) (bool, humane.Error)
}

// WithToolServers serves the MCP servers behind the gateway.
func WithToolServers(servers ToolServers) Option {
	return func(handler *Handler) { handler.tools = servers }
}

// toolProblem gives the problems of the portal their status.
func toolProblem(problem humane.Error) humane.Error {
	if _, unknown := errors.AsType[*portal.UnknownError](problem); unknown {
		return refusal(http.StatusNotFound, problem)
	}

	if _, nothing := errors.AsType[*portal.NothingToDoError](problem); nothing {
		return refusal(http.StatusConflict, problem)
	}

	return problem
}

func moment(at time.Time) *time.Time {
	if at.IsZero() {
		return nil
	}

	return &at
}

// toolServers lists the MCP servers the caller may use.
func (handler *Handler) toolServers(ctx context.Context, request call) (reply, humane.Error) {
	list := v1alpha1.ToolServerList{Items: []v1alpha1.ToolServer{}}
	if handler.tools == nil {
		return list, nil
	}

	entries, readErr := handler.tools.Servers(ctx, request.principal)
	if readErr != nil {
		return nil, readErr
	}

	overview, overviewErr := handler.toolOverview(ctx)
	if overviewErr != nil {
		return nil, overviewErr
	}

	stops := handler.stopsFor(ctx, request)

	for _, entry := range entries {
		server := v1alpha1.ToolServer{
			Off:   stops(entry.Key),
			Tools: toolsOpen,
			Key:   entry.Key, Title: entry.Title, Description: entry.Description, URL: entry.URL, SignIn: "none", Status: string(entry.Status),
			Scopes: entry.Scopes, ConnectedAt: moment(entry.ConnectedAt), RenewedAt: moment(entry.RenewedAt), CallsPerMinute: entry.CallsPerMinute,
		}

		// Every server's address is the combined one and its key.
		list.Address = strings.TrimSuffix(entry.URL, "/"+entry.Key)

		if entry.Personal {
			server.SignIn = "personal"
		}

		if server.Title == "" {
			server.Title = entry.Key
		}

		if summary, pinned := overview[entry.Key]; pinned {
			server.Tools, server.ToolCount = toolsPinned, &summary.Approved

			// What waits is for the people who can look at it.
			if request.seesAll() {
				server.Waiting = &summary.Waiting
			}
		}

		list.Items = append(list.Items, server)
	}

	return list, nil
}

// toolOverview returns how the tools of the pinned servers stand.
func (handler *Handler) toolOverview(ctx context.Context) (map[string]catalog.Summary, humane.Error) {
	if handler.review == nil {
		return map[string]catalog.Summary{}, nil
	}

	return handler.review.Overview(ctx)
}

// noToolServers is the answer of a gateway without MCP servers.
func noToolServers(key string) humane.Error {
	return refusal(http.StatusNotFound, &portal.UnknownError{Server: key})
}

// connectToolServer starts the caller's sign-in at an MCP server.
func (handler *Handler) connectToolServer(ctx context.Context, request call) (reply, humane.Error) {
	key := request.PathValue("server")
	if handler.tools == nil {
		return nil, noToolServers(key)
	}

	address, startErr := handler.tools.Connect(ctx, request.principal, key)
	if startErr != nil {
		return nil, toolProblem(startErr)
	}

	return v1alpha1.ToolConnectionStart{URL: address, ExpiresAt: handler.clock().Add(connect.Lifetime)}, nil
}

// disconnectToolServer removes the caller's sign-in at an MCP server.
func (handler *Handler) disconnectToolServer(ctx context.Context, request call) (reply, humane.Error) {
	key := request.PathValue("server")
	if handler.tools == nil {
		return nil, noToolServers(key)
	}

	before, readErr := handler.tools.Servers(ctx, request.principal)
	if readErr != nil {
		return nil, readErr
	}

	removed := false

	for _, entry := range before {
		removed = removed || entry.Key == key && (entry.Status == portal.Connected || entry.Status == portal.Expired)
	}

	revoked, endErr := handler.tools.Disconnect(ctx, request.principal, key)
	if endErr != nil {
		return nil, toolProblem(endErr)
	}

	if removed {
		// The sign-in is gone either way, so a log that can't be written
		// doesn't fail the request. It is said where an operator reads.
		details := map[string]string{"revoked": strconv.FormatBool(revoked)}
		if recordErr := handler.store.Record(ctx, handler.entry(request, ActionToolDisconnect, key, details)); recordErr != nil {
			handler.logger.Ctx(ctx).Error("the audit log has no entry for a disconnect", zap.String("server", key), zap.Error(recordErr))
		}
	}

	return v1alpha1.ToolConnectionEnd{Removed: removed, Revoked: revoked}, nil
}
