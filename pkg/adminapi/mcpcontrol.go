package adminapi

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"go.uber.org/zap"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/session"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/stop"
	"github.com/spechtlabs/ai-gateway/pkg/store"
)

// The audit log's actions for the switches of MCP.
const (
	// ActionToolsOff is every MCP request refused, and ActionToolsOn the
	// end of that. Their target is `mcp`.
	ActionToolsOff = "mcp.off"
	ActionToolsOn  = "mcp.on"

	// ActionServerDisable is one server switched off, and
	// ActionServerEnable on again. Their target is the server.
	ActionServerDisable = "mcp.server.disable"
	ActionServerEnable  = "mcp.server.enable"

	// ActionSessionEnd is one session ended. Its target is the person, or
	// the session where nobody made a call in it.
	ActionSessionEnd = "mcp.session.end"

	// ActionDisconnect is a person cut off from servers by an
	// administrator. Its target is the person.
	ActionDisconnect = "mcp.user.disconnect"

	// targetAll is the target of the switch for everything.
	targetAll = "mcp"

	// fieldReason is the field of a request, and of the details of an
	// audit entry, that says why.
	fieldReason = "reason"

	signInPersonal = "personal"
	signInShared   = "shared"
)

// ToolControl is what administrators do to end access to MCP servers.
// *stop.Control is one.
type ToolControl interface {
	// Servers returns the servers, sorted by key.
	Servers() []stop.Server

	// Server returns one server.
	Server(key string) (stop.Server, bool)

	// Current returns what is stopped.
	Current(ctx context.Context) (stop.Stops, humane.Error)

	// Set switches something off, and Lift on again.
	Set(ctx context.Context, item stop.Stop, entry v1alpha1.AuditEntry) humane.Error
	Lift(ctx context.Context, item stop.Stop, entry v1alpha1.AuditEntry) (bool, humane.Error)

	// Disconnect removes the sign-ins of a person, at one server or at
	// all of them for an empty key.
	Disconnect(ctx context.Context, user, server string) ([]stop.Removed, humane.Error)
}

// WithToolControl serves the switches of MCP.
func WithToolControl(control ToolControl) Option {
	return func(handler *Handler) { handler.control = control }
}

// controlProblem gives the problems of a switch their status. One that is
// in effect and not written down is the database being away.
func controlProblem(problem humane.Error) humane.Error {
	if _, notStored := errors.AsType[*stop.NotStoredError](problem); notStored {
		return refusal(http.StatusServiceUnavailable, problem)
	}

	return problem
}

// controlled returns the switches, or an error where the gateway has no
// MCP server.
func (handler *Handler) controlled() (ToolControl, humane.Error) {
	if handler.control == nil {
		return nil, refusal(http.StatusNotFound, humane.New("This gateway has no MCP servers.", "Add one under `mcp.servers` in the configuration."))
	}

	return handler.control, nil
}

func stopOf(item stop.Stop) *v1alpha1.ToolStop {
	return &v1alpha1.ToolStop{At: item.At, By: item.By, ByName: item.ByName, Reason: item.Reason}
}

// toolControl says what is switched off, and how many people each server
// has.
func (handler *Handler) toolControl(ctx context.Context, _ call) (reply, humane.Error) {
	return handler.controlState(ctx, 0)
}

func (handler *Handler) controlState(ctx context.Context, disconnected int) (reply, humane.Error) {
	control, controlErr := handler.controlled()
	if controlErr != nil {
		return nil, controlErr
	}

	stops, stopsErr := control.Current(ctx)
	if stopsErr != nil {
		return nil, stopsErr
	}

	people, peopleErr := handler.store.Connected(ctx, "")
	if peopleErr != nil {
		return nil, peopleErr
	}

	connected := map[string]int{}
	for _, person := range people {
		connected[person.Server]++
	}

	answer := v1alpha1.ToolControl{Servers: make([]v1alpha1.ControlledServer, 0, len(control.Servers())), Disconnected: disconnected}

	if off, isOff := stops.Find(stop.KindOff, "", ""); isOff {
		answer.Off = stopOf(off)
	}

	for _, server := range control.Servers() {
		listed := v1alpha1.ControlledServer{Key: server.Key, Title: server.Title, SignIn: signInShared, Connected: connected[server.Key]}
		if server.Personal {
			listed.SignIn = signInPersonal
		}

		if disabled, isDisabled := stops.Find(stop.KindServer, server.Key, ""); isDisabled {
			listed.Disabled = stopOf(disabled)
		}

		answer.Servers = append(answer.Servers, listed)
	}

	return answer, nil
}

// toolsOff refuses every MCP request from now on.
func (handler *Handler) toolsOff(ctx context.Context, request call) (reply, humane.Error) {
	control, controlErr := handler.controlled()
	if controlErr != nil {
		return nil, controlErr
	}

	var order v1alpha1.ToolStopOrder
	if bodyErr := decode(request, &order); bodyErr != nil {
		return nil, bodyErr
	}

	reason, reasonErr := required(fieldReason, order.Reason)
	if reasonErr != nil {
		return nil, reasonErr
	}

	item := stop.Stop{Kind: stop.KindOff, At: handler.clock().UTC(), By: request.principal.ID, Reason: reason}
	if setErr := control.Set(ctx, item, handler.entry(request, ActionToolsOff, targetAll, map[string]string{fieldReason: reason})); setErr != nil {
		return nil, controlProblem(setErr)
	}

	return handler.controlState(ctx, 0)
}

// toolsOn ends that.
func (handler *Handler) toolsOn(ctx context.Context, request call) (reply, humane.Error) {
	control, controlErr := handler.controlled()
	if controlErr != nil {
		return nil, controlErr
	}

	if _, liftErr := control.Lift(ctx, stop.Stop{Kind: stop.KindOff}, handler.entry(request, ActionToolsOn, targetAll, nil)); liftErr != nil {
		return nil, controlProblem(liftErr)
	}

	return handler.controlState(ctx, 0)
}

// controlledServer returns the server a request names.
func (handler *Handler) controlledServer(request call) (ToolControl, stop.Server, humane.Error) {
	control, controlErr := handler.controlled()
	if controlErr != nil {
		return nil, stop.Server{}, controlErr
	}

	server, known := control.Server(request.PathValue("server"))
	if !known {
		return nil, stop.Server{}, refusal(http.StatusNotFound, humane.New("This gateway has no MCP server of that name.", "`aigw mcp list` shows the servers."))
	}

	return control, server, nil
}

// disableServer keeps everyone from one server, and removes their
// sign-ins there if asked to.
func (handler *Handler) disableServer(ctx context.Context, request call) (reply, humane.Error) {
	control, server, serverErr := handler.controlledServer(request)
	if serverErr != nil {
		return nil, serverErr
	}

	var order v1alpha1.ToolStopOrder
	if bodyErr := decode(request, &order); bodyErr != nil {
		return nil, bodyErr
	}

	reason, reasonErr := required(fieldReason, order.Reason)
	if reasonErr != nil {
		return nil, reasonErr
	}

	details := map[string]string{fieldReason: reason}
	if order.Disconnect {
		details["disconnect"] = "everyone"
	}

	// The switch comes first: once nobody reaches the server, removing
	// the sign-ins can take its time.
	item := stop.Stop{Kind: stop.KindServer, Subject: server.Key, At: handler.clock().UTC(), By: request.principal.ID, Reason: reason}
	if setErr := control.Set(ctx, item, handler.entry(request, ActionServerDisable, server.Key, details)); setErr != nil {
		return nil, controlProblem(setErr)
	}

	removed := 0

	if order.Disconnect {
		count, removeErr := handler.disconnectEveryone(ctx, control, server.Key)
		if removeErr != nil {
			return nil, humane.Wrap(removeErr, "The server is switched off, but not every sign-in there was removed: "+strconv.Itoa(count)+" were.",
				"Send the request again to remove the rest. Nobody reaches the server in the meantime.")
		}

		removed = count
	}

	return handler.controlState(ctx, removed)
}

// disconnectEveryone removes every sign-in at a server and returns how
// many it removed.
func (handler *Handler) disconnectEveryone(ctx context.Context, control ToolControl, server string) (int, humane.Error) {
	people, peopleErr := handler.store.Connected(ctx, server)
	if peopleErr != nil {
		return 0, peopleErr
	}

	count := 0

	for _, person := range people {
		removed, removeErr := control.Disconnect(ctx, person.User, server)
		count += len(removed)

		if removeErr != nil {
			return count, removeErr
		}
	}

	return count, nil
}

// enableServer lets people reach a server again.
func (handler *Handler) enableServer(ctx context.Context, request call) (reply, humane.Error) {
	control, server, serverErr := handler.controlledServer(request)
	if serverErr != nil {
		return nil, serverErr
	}

	item := stop.Stop{Kind: stop.KindServer, Subject: server.Key}
	if _, liftErr := control.Lift(ctx, item, handler.entry(request, ActionServerEnable, server.Key, nil)); liftErr != nil {
		return nil, controlProblem(liftErr)
	}

	return handler.controlState(ctx, 0)
}

// toolConnections lists who has a sign-in at MCP servers.
func (handler *Handler) toolConnections(ctx context.Context, request call) (reply, humane.Error) {
	if _, controlErr := handler.controlled(); controlErr != nil {
		return nil, controlErr
	}

	people, peopleErr := handler.store.Connected(ctx, request.URL.Query().Get("server"))
	if peopleErr != nil {
		return nil, peopleErr
	}

	list := v1alpha1.PersonConnectionList{Items: make([]v1alpha1.PersonConnection, 0, len(people)), Truncated: len(people) >= store.MaxConnected}

	for _, person := range people {
		list.Items = append(list.Items, v1alpha1.PersonConnection{
			User: person.User, UserName: person.UserName, Server: person.Server, Lost: person.Lost,
			ConnectedAt: person.ConnectedAt, RenewedAt: person.RenewedAt,
		})
	}

	return list, nil
}

// disconnectPerson removes the sign-ins of a person and closes what they
// have open, at one server or at all of them.
func (handler *Handler) disconnectPerson(ctx context.Context, request call) (reply, humane.Error) {
	control, controlErr := handler.controlled()
	if controlErr != nil {
		return nil, controlErr
	}

	var order v1alpha1.ToolDisconnectionOrder
	if bodyErr := decode(request, &order); bodyErr != nil {
		return nil, bodyErr
	}

	user, userErr := required("user", order.User)
	if userErr != nil {
		return nil, userErr
	}

	if _, known := control.Server(order.Server); order.Server != "" && !known {
		return nil, refusal(http.StatusNotFound, humane.New("This gateway has no MCP server of that name.", "Leave `server` out to cut the person off from every server."))
	}

	if len(order.Reason) > maxReason {
		return nil, badRequest("The reason is too long.", "Use at most "+strconv.Itoa(maxReason)+" characters.")
	}

	// The sign-ins go first, so that what the cut closes can't come back
	// with the same token.
	removed, removeErr := control.Disconnect(ctx, user, order.Server)
	if removeErr != nil {
		return nil, humane.Wrap(removeErr, "Not every sign-in of the person was removed.", "Send the request again.")
	}

	// A program that signed in for the person has tokens of the gateway's
	// own, which would outlive the cut by renewing themselves.
	programs, endErr := handler.endGrants(ctx, user, order.Server, request.principal.ID)
	if endErr != nil {
		return nil, humane.Wrap(endErr, "Not every program of the person lost its access.", "Send the request again.")
	}

	answer := v1alpha1.ToolDisconnection{Removed: make([]v1alpha1.RemovedConnection, 0, len(removed))}
	servers := make([]string, 0, len(removed))

	for _, gone := range removed {
		answer.Removed = append(answer.Removed, v1alpha1.RemovedConnection{Server: gone.Server, Revoked: gone.Revoked})
		servers = append(servers, gone.Server)
	}

	now := handler.clock().UTC()
	details := map[string]string{"server": order.Server, "removed": strings.Join(servers, ", "), "programs": strings.Join(programs, ", "), fieldReason: strings.TrimSpace(order.Reason)}
	item := stop.Stop{Kind: stop.KindCut, Subject: user, Scope: order.Server, At: now, By: request.principal.ID, Until: now.Add(stop.CutLifetime)}

	if setErr := control.Set(ctx, item, handler.entry(request, ActionDisconnect, user, details)); setErr != nil {
		return nil, controlProblem(setErr)
	}

	return answer, nil
}

// endGrants ends what a person allowed programs to do at one server, or
// at all of them, and returns the names of the programs. Where no program
// signs in with OAuth there is nothing to end.
func (handler *Handler) endGrants(ctx context.Context, user, server, actor string) ([]string, humane.Error) {
	if handler.clients == nil {
		return nil, nil
	}

	grants, listErr := handler.clients.Grants(ctx, user)
	if listErr != nil {
		return nil, listErr
	}

	programs := make([]string, 0, len(grants))

	for _, grant := range grants {
		if server != "" && grant.Server != server {
			continue
		}

		if _, _, endErr := handler.clients.End(ctx, grant.ID, user, actor, "an administrator disconnected the person"); endErr != nil {
			return programs, endErr
		}

		programs = append(programs, cmp.Or(grant.ClientName, grant.ClientID)+" at "+grant.Server)
	}

	return programs, nil
}

// toolSessions lists the sessions of the last day in which a tool was
// called.
func (handler *Handler) toolSessions(ctx context.Context, _ call) (reply, humane.Error) {
	control, controlErr := handler.controlled()
	if controlErr != nil {
		return nil, controlErr
	}

	stops, stopsErr := control.Current(ctx)
	if stopsErr != nil {
		return nil, stopsErr
	}

	sessions, sessionsErr := handler.store.CallSessions(ctx, handler.clock().Add(-session.Lifetime))
	if sessionsErr != nil {
		return nil, sessionsErr
	}

	list := v1alpha1.ToolSessionList{Items: make([]v1alpha1.ToolSession, 0, len(sessions))}

	for _, held := range sessions {
		listed := v1alpha1.ToolSession{
			Session: held.Session, User: held.User, UserName: held.UserName, Server: held.Server, Client: held.Client,
			First: held.First, Last: held.Last, Calls: held.Calls, Denied: held.Denied,
		}

		if ended, isEnded := stops.Find(stop.KindSession, held.Session, ""); isEnded {
			listed.Ended = stopOf(ended)
		}

		list.Items = append(list.Items, listed)
	}

	return list, nil
}

// endSession ends one session of a client. Its open streams close, and
// its next request gets the answer that makes a client start over.
func (handler *Handler) endSession(ctx context.Context, request call) (reply, humane.Error) {
	control, controlErr := handler.controlled()
	if controlErr != nil {
		return nil, controlErr
	}

	var order v1alpha1.ToolSessionEndOrder
	if bodyErr := decode(request, &order); bodyErr != nil {
		return nil, bodyErr
	}

	id, idErr := required("session", order.Session)
	if idErr != nil {
		return nil, idErr
	}

	if len(order.Reason) > maxReason {
		return nil, badRequest("The reason is too long.", "Use at most "+strconv.Itoa(maxReason)+" characters.")
	}

	// Whose it is, for the audit log. A session nobody called a tool in
	// is not in the list, and can be ended all the same.
	target, details := id, map[string]string{"session": id, fieldReason: strings.TrimSpace(order.Reason)}

	sessions, sessionsErr := handler.store.CallSessions(ctx, handler.clock().Add(-session.Lifetime))
	if sessionsErr != nil {
		handler.logger.Ctx(ctx).Warn("a session is ended without knowing whose it is", zap.Error(sessionsErr))
	}

	for _, held := range sessions {
		if held.Session == id {
			target, details["server"] = held.User, held.Server
		}
	}

	now := handler.clock().UTC()
	item := stop.Stop{Kind: stop.KindSession, Subject: id, At: now, By: request.principal.ID, Reason: strings.TrimSpace(order.Reason), Until: now.Add(session.Lifetime)}

	if setErr := control.Set(ctx, item, handler.entry(request, ActionSessionEnd, target, details)); setErr != nil {
		return nil, controlProblem(setErr)
	}

	return stopOf(item), nil
}

// cutOff removes the sign-ins a blocked person has at MCP servers. The
// block itself keeps them out and closes what they have open, so this
// only takes the tokens away, and a failure is for the log.
func (handler *Handler) cutOff(ctx context.Context, user string) {
	if handler.control == nil {
		return
	}

	if removed, removeErr := handler.control.Disconnect(ctx, user, ""); removeErr != nil {
		handler.logger.Ctx(ctx).Error("a blocked person keeps sign-ins at MCP servers", zap.String("user", user), zap.Int("removed", len(removed)), zap.Error(removeErr))
	}
}

// stopsFor returns what says whether a server is switched off, as the
// caller may know it. The list of servers is worth more than this detail:
// if the switches can't be read, it goes without, and the log says so.
func (handler *Handler) stopsFor(ctx context.Context, request call) func(server string) *v1alpha1.ToolStop {
	nothing := func(string) *v1alpha1.ToolStop { return nil }
	if handler.control == nil {
		return nothing
	}

	stops, stopsErr := handler.control.Current(ctx)
	if stopsErr != nil {
		handler.logger.Ctx(ctx).Warn("the list of MCP servers goes without the switches", zap.Error(stopsErr))

		return nothing
	}

	return func(server string) *v1alpha1.ToolStop {
		item, found := stops.Find(stop.KindOff, "", "")
		if !found {
			item, found = stops.Find(stop.KindServer, server, "")
		}

		if !found {
			return nil
		}

		shown := stopOf(item)
		if !request.seesAll() {
			shown.By, shown.ByName = "", ""
		}

		return shown
	}
}
