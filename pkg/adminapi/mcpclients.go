package adminapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/identity"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/issuer"
)

// ClientSignIn is the gateway as the authorization server of its MCP
// endpoints. *issuer.Server has these methods.
type ClientSignIn interface {
	// Pending returns a request that waits for a person's answer.
	Pending(ctx context.Context, id string) (issuer.Request, humane.Error)

	// May reports whether a person may use the MCP server of a request.
	May(principal identity.Principal, request issuer.Request) bool

	// Decide takes the answer and returns where the browser goes.
	Decide(ctx context.Context, id string, signedIn issuer.Person, principal identity.Principal, allow bool) (string, humane.Error)

	// Grants lists what a person allowed.
	Grants(ctx context.Context, user string) ([]issuer.Grant, humane.Error)

	// End deletes a grant, of the user if one is given.
	End(ctx context.Context, grant, user, actor, reason string) (issuer.Grant, bool, humane.Error)
}

// WithClientSignIn adds the consent page's routes and the list of the
// programs a person allowed. `titles` are the names of the MCP servers by
// key, and `keep` is how long a yes lasts.
func WithClientSignIn(server ClientSignIn, titles map[string]string, keep time.Duration) Option {
	return func(handler *Handler) {
		handler.clients, handler.serverTitles, handler.keepClients = server, titles, keep
	}
}

func (handler *Handler) clientSignIn() (ClientSignIn, humane.Error) {
	if handler.clients == nil {
		return nil, refusal(http.StatusNotFound, humane.New("Programs can't sign in with OAuth at this gateway.",
			"An administrator turns it on with `mcp.clients.signIn`."))
	}

	return handler.clients, nil
}

// noRequest is the answer for a request that is closed, was never there,
// or is not open any more.
func noRequest(cause humane.Error) humane.Error {
	if errors.Is(cause, issuer.ErrNoRequest) {
		return refusal(http.StatusNotFound, cause)
	}

	return refusal(http.StatusServiceUnavailable, cause)
}

// clientAuthorization shows what a program asks for.
func (handler *Handler) clientAuthorization(ctx context.Context, request call) (reply, humane.Error) {
	clients, clientsErr := handler.clientSignIn()
	if clientsErr != nil {
		return nil, clientsErr
	}

	pending, pendingErr := clients.Pending(ctx, request.PathValue("id"))
	if pendingErr != nil {
		return nil, noRequest(pendingErr)
	}

	if pending.Problem != "" {
		return v1alpha1.ClientAuthorization{ID: pending.ID, Problem: pending.Problem}, nil
	}

	shown := v1alpha1.ClientAuthorization{
		ID: pending.ID, Client: pending.Client.Name, ClientID: pending.Client.ID, Known: string(pending.Client.Source),
		RedirectTo: pending.RedirectHost(), Server: pending.Server, ServerTitle: handler.serverTitles[pending.Server],
		Allowed: clients.May(request.principal, pending),
	}

	if hours := int(handler.keepClients / time.Hour); hours >= 48 {
		shown.Days = hours / 24
	} else {
		shown.Hours = max(hours, 1)
	}

	return shown, nil
}

// decideClient takes the person's answer.
func (handler *Handler) decideClient(ctx context.Context, request call) (reply, humane.Error) {
	clients, clientsErr := handler.clientSignIn()
	if clientsErr != nil {
		return nil, clientsErr
	}

	var decision v1alpha1.ClientDecision
	if bodyErr := decode(request, &decision); bodyErr != nil {
		return nil, bodyErr
	}

	redirect, decideErr := clients.Decide(ctx, request.PathValue("id"), issuer.PersonOf(request.signedIn), request.principal, decision.Allow)

	switch {
	case decideErr == nil:
		return v1alpha1.ClientRedirect{Redirect: redirect}, nil
	case errors.Is(decideErr, issuer.ErrNotAllowed):
		return nil, refusal(http.StatusForbidden, decideErr)
	default:
		return nil, noRequest(decideErr)
	}
}

// clientGrants lists the programs a person allowed: the caller, or
// somebody else for a viewer.
func (handler *Handler) clientGrants(ctx context.Context, request call) (reply, humane.Error) {
	list := v1alpha1.ClientGrantList{Items: []v1alpha1.ClientGrant{}}
	if handler.clients == nil {
		return list, nil
	}

	list.Enabled = true

	user := request.principal.ID
	if other := request.URL.Query().Get("user"); other != "" && other != user {
		if !request.seesAll() {
			return nil, refusal(http.StatusForbidden, humane.New("You only see the programs you allowed yourself.", "Leave `user` out."))
		}

		user = other
	}

	grants, grantsErr := handler.clients.Grants(ctx, user)
	if grantsErr != nil {
		return nil, grantsErr
	}

	for _, grant := range grants {
		list.Items = append(list.Items, handler.shownGrant(grant))
	}

	return list, nil
}

func (handler *Handler) shownGrant(grant issuer.Grant) v1alpha1.ClientGrant {
	return v1alpha1.ClientGrant{
		ID: grant.ID, User: grant.Person.ID, UserName: grant.Person.Name, Client: grant.ClientName, ClientID: grant.ClientID,
		Server: grant.Server, ServerTitle: handler.serverTitles[grant.Server],
		CreatedAt: grant.CreatedAt, UsedAt: grant.UsedAt, ExpiresAt: grant.ExpiresAt,
	}
}

// endClientGrant takes a program's access away: the caller's own, or
// anybody's for an admin.
func (handler *Handler) endClientGrant(ctx context.Context, request call) (reply, humane.Error) {
	clients, clientsErr := handler.clientSignIn()
	if clientsErr != nil {
		return nil, clientsErr
	}

	owner, reason := request.principal.ID, "the person removed it"
	if request.role == roleAdmin {
		owner, reason = "", "an administrator removed it"
	}

	grant, found, endErr := clients.End(ctx, request.PathValue("id"), owner, request.principal.ID, reason)
	if endErr != nil {
		return nil, endErr
	}

	if !found {
		return nil, refusal(http.StatusNotFound, humane.New("There is no such program among the ones you allowed.",
			"List them with `aigw mcp clients`."))
	}

	return handler.shownGrant(grant), nil
}
