package adminapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"go.uber.org/zap"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/identity"
	"github.com/spechtlabs/ai-gateway/pkg/identity/session"
)

const (
	// readTimeout bounds a question to the store.
	readTimeout = 60 * time.Second

	// changeTimeout bounds a change. It goes on when the browser leaves, so
	// that Postgres and Redis don't end up with half of it each.
	changeTimeout = 20 * time.Second
)

// role is what a caller may do.
type role string

const (
	// roleUser sees their own usage.
	roleUser role = "user"

	// roleViewer sees everyone's.
	roleViewer role = "viewer"

	// roleAdmin also changes things.
	roleAdmin role = "admin"
)

// call is one request with what is known about the caller.
type call struct {
	*http.Request

	principal identity.Principal
	role      role

	// signedIn is the caller before the directory was asked.
	signedIn identity.Principal
}

// seesAll reports whether the caller may look at other people's usage.
func (request call) seesAll() bool {
	return request.role != roleUser
}

// reply is what a route answers with: one of the types in api/v1alpha1.
type reply any

// route is an address of the API.
type route struct {
	pattern string

	// need is the least role.
	need role

	// changes is set when the route changes something.
	changes bool

	// maxBody bounds the body, if it may be larger than usual.
	maxBody int64

	// handle returns the answer. Nothing means 204.
	handle func(ctx context.Context, request call) (reply, humane.Error)
}

// routes is the whole API. A test compares it with the OpenAPI document.
func (handler *Handler) routes() []route {
	return []route{
		{pattern: "GET /api/v1/me", need: roleUser, handle: handler.me},
		{pattern: "GET /api/v1/budgets/me", need: roleUser, handle: handler.myBudgets},
		{pattern: "GET /api/v1/models", need: roleUser, handle: handler.models},
		{pattern: "GET /api/v1/connect", need: roleUser, handle: handler.connect},
		{pattern: "GET /api/v1/usage/events", need: roleUser, handle: handler.usageEvents},
		{pattern: "GET /api/v1/usage/events/{id}/decision", need: roleUser, handle: handler.decision},
		// The handler asks for more than a role: an admin who is a reader of
		// content too.
		{pattern: "GET /api/v1/usage/events/{id}/content", need: roleUser, handle: handler.storedContent},
		{pattern: "GET /api/v1/usage/summary", need: roleUser, handle: handler.usageSummary},
		{pattern: "GET /api/v1/refusals", need: roleUser, handle: handler.refusals},
		{pattern: "GET /api/v1/mcp/calls", need: roleUser, handle: handler.toolCalls},
		{pattern: "GET /api/v1/sessions", need: roleUser, handle: handler.sessions},
		{pattern: "GET /api/v1/sessions/{id}", need: roleUser, handle: handler.session},
		{pattern: "GET /api/v1/filter/properties", need: roleUser, handle: filterProperties},
		{pattern: "GET /api/v1/mcp/servers", need: roleUser, handle: handler.toolServers},
		{pattern: "POST /api/v1/mcp/servers/{server}/connection", need: roleUser, changes: true, handle: handler.connectToolServer},
		{pattern: "DELETE /api/v1/mcp/servers/{server}/connection", need: roleUser, changes: true, handle: handler.disconnectToolServer},

		{pattern: "GET /api/v1/mcp/servers/{server}/tools", need: roleViewer, handle: handler.toolReview},
		{pattern: "GET /api/v1/mcp/control", need: roleViewer, handle: handler.toolControl},
		{pattern: "GET /api/v1/mcp/connections", need: roleViewer, handle: handler.toolConnections},
		{pattern: "GET /api/v1/mcp/sessions", need: roleViewer, handle: handler.toolSessions},
		{pattern: "GET /api/v1/mcp/authorizations/{id}", need: roleUser, handle: handler.clientAuthorization},
		{pattern: "GET /api/v1/mcp/clients", need: roleUser, handle: handler.clientGrants},
		{pattern: "GET /api/v1/users", need: roleViewer, handle: handler.users},
		{pattern: "GET /api/v1/users/{id}", need: roleViewer, handle: handler.user},
		{pattern: "GET /api/v1/users/{id}/budgets", need: roleViewer, handle: handler.userBudgets},
		{pattern: "GET /api/v1/groups", need: roleViewer, handle: handler.groups},
		{pattern: "GET /api/v1/groups/{id}", need: roleViewer, handle: handler.group},
		{pattern: "GET /api/v1/grants", need: roleViewer, handle: handler.grants},
		{pattern: "GET /api/v1/upstreams", need: roleViewer, handle: handler.upstreams},
		{pattern: "GET /api/v1/health", need: roleViewer, handle: handler.health},
		{pattern: "GET /api/v1/config", need: roleViewer, handle: handler.configuration},
		{pattern: "GET /api/v1/audit", need: roleViewer, handle: handler.audit},
		{pattern: "GET /api/v1/shadow/reports", need: roleViewer, handle: handler.shadowReports},

		{pattern: "POST /api/v1/mcp/servers/{server}/tools/check", need: roleAdmin, changes: true, handle: handler.checkTools},
		{pattern: "POST /api/v1/mcp/servers/{server}/tools/approvals", need: roleAdmin, changes: true, handle: handler.approveTools},
		{pattern: "DELETE /api/v1/mcp/servers/{server}/tools/{tool}/approval", need: roleAdmin, changes: true, handle: handler.revokeTool},
		{pattern: "PUT /api/v1/mcp/control/off", need: roleAdmin, changes: true, handle: handler.toolsOff},
		{pattern: "DELETE /api/v1/mcp/control/off", need: roleAdmin, changes: true, handle: handler.toolsOn},
		{pattern: "PUT /api/v1/mcp/servers/{server}/disabled", need: roleAdmin, changes: true, handle: handler.disableServer},
		{pattern: "DELETE /api/v1/mcp/servers/{server}/disabled", need: roleAdmin, changes: true, handle: handler.enableServer},
		{pattern: "POST /api/v1/mcp/disconnections", need: roleAdmin, changes: true, handle: handler.disconnectPerson},
		{pattern: "POST /api/v1/mcp/sessions/endings", need: roleAdmin, changes: true, handle: handler.endSession},
		{pattern: "POST /api/v1/mcp/authorizations/{id}", need: roleUser, changes: true, handle: handler.decideClient},
		{pattern: "DELETE /api/v1/mcp/clients/{id}", need: roleUser, changes: true, handle: handler.endClientGrant},
		{pattern: "POST /api/v1/users/{id}/block", need: roleAdmin, changes: true, handle: handler.block},
		{pattern: "DELETE /api/v1/users/{id}/block", need: roleAdmin, changes: true, handle: handler.unblock},
		{pattern: "POST /api/v1/grants", need: roleAdmin, changes: true, handle: handler.addGrant},
		{pattern: "DELETE /api/v1/grants/{id}", need: roleAdmin, changes: true, handle: handler.revokeGrant},
		{pattern: "POST /api/v1/shadow/runs", need: roleAdmin, changes: true, maxBody: maxPolicyBody, handle: handler.startShadow},
		{pattern: "DELETE /api/v1/shadow/runs/{id}", need: roleAdmin, changes: true, handle: handler.stopShadow},
	}
}

// serve checks the caller before the route runs.
func (handler *Handler) serve(route route) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		checked, problem := handler.admit(route, request)
		if problem != nil {
			handler.refuse(writer, request, problem)

			return
		}

		ctx, timeout := request.Context(), readTimeout
		if route.changes {
			ctx, timeout = context.WithoutCancel(ctx), changeTimeout
			request.Body = http.MaxBytesReader(writer, request.Body, max(maxBody, route.maxBody))
		}

		ctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()

		answer, problem := route.handle(ctx, checked)
		if problem != nil {
			handler.refuse(writer, request, problem)

			return
		}

		handler.answer(writer, request, answer)
	})
}

// admit finds out who calls, and whether they may use the route.
func (handler *Handler) admit(route route, request *http.Request) (call, humane.Error) {
	caller, callerErr := handler.callers.Authenticate(request)
	if callerErr != nil {
		_, stateAway := errors.AsType[*session.StateError](callerErr)
		if stateAway || errors.Is(callerErr, identity.ErrIssuerUnreachable) {
			return call{}, refusal(http.StatusServiceUnavailable, callerErr)
		}

		// The token is fine and the account isn't, so signing in again
		// doesn't help, and a client must not try.
		if errors.Is(callerErr, identity.ErrDeactivated) {
			return call{}, &statusError{problem: callerErr, status: http.StatusForbidden, code: CodeDeactivated}
		}

		if errors.Is(callerErr, identity.ErrNotProvisioned) {
			return call{}, &statusError{problem: callerErr, status: http.StatusForbidden, code: CodeNotProvisioned}
		}

		return call{}, refusal(http.StatusUnauthorized, callerErr)
	}

	if route.changes && caller.Cookie && request.Header.Get(session.CSRFHeader) != "1" {
		return call{}, refusal(http.StatusForbidden, humane.New("The "+session.CSRFHeader+" header is missing.", "Send `"+session.CSRFHeader+": 1`."))
	}

	granted, roleErr := handler.roleOf(request.Context(), caller.Principal, route.changes)
	if roleErr != nil {
		return call{}, roleErr
	}

	if route.need == roleAdmin && granted != roleAdmin {
		return call{}, refusal(http.StatusForbidden, humane.New("Only admins can change this.", "Ask an admin."))
	}

	if route.need == roleViewer && granted == roleUser {
		return call{}, refusal(http.StatusForbidden, humane.New("This needs the viewer or admin role.", "Ask an admin for the role."))
	}

	return call{Request: request, principal: caller.Principal, role: granted, signedIn: caller.SignedIn}, nil
}

// roleOf returns the caller's role. A blocked admin is an ordinary user.
// Otherwise they could let themselves in again.
func (handler *Handler) roleOf(ctx context.Context, principal identity.Principal, changes bool) (role, humane.Error) {
	granted := roleAdmin

	if !principal.HasRole(handler.adminGroups) {
		granted = roleViewer

		if !principal.HasRole(handler.viewerGroups) {
			return roleUser, nil
		}
	}

	snapshot, snapshotErr := handler.state.Snapshot(ctx)
	if snapshotErr != nil {
		if changes {
			return "", refusal(http.StatusServiceUnavailable, humane.Wrap(snapshotErr, "Nothing can be changed while Redis is away.", "Try again in a few seconds."))
		}

		// Admins need the pages most when something is broken.
		handler.logger.Ctx(ctx).Warn("blocked users are unknown, so the role wasn't checked", zap.String("user", principal.ID), zap.Error(snapshotErr))

		return granted, nil
	}

	if _, blocked := snapshot.Blocked[principal.ID]; blocked {
		return roleUser, nil
	}

	return granted, nil
}

// unknown answers every other path below /api/.
func (handler *Handler) unknown(writer http.ResponseWriter, request *http.Request) {
	handler.refuse(writer, request, refusal(http.StatusNotFound, humane.New("There is no such endpoint.", "Check the method and the path.")))
}

func (handler *Handler) me(ctx context.Context, request call) (reply, humane.Error) { //nolint:golint-sl,nolintlint // Nothing here can fail.
	return v1alpha1.Me{
		User: request.principal.ID, Name: request.principal.Name,
		Groups: append([]string{}, request.principal.Groups...), Role: string(request.role), Support: handler.support,
		ContentStorage: handler.contentStorage(ctx),
	}, nil
}

func (handler *Handler) audit(ctx context.Context, request call) (reply, humane.Error) {
	return handler.store.Audit(ctx, request.URL.Query().Get("page"))
}

// entry starts an entry of the audit log.
func (handler *Handler) entry(request call, action, target string, details map[string]string) v1alpha1.AuditEntry {
	return v1alpha1.AuditEntry{At: handler.clock().UTC(), Actor: request.principal.ID, Action: action, Target: target, Details: details}
}
