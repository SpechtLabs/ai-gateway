package issuer

import (
	"cmp"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/id"
	"github.com/spechtlabs/ai-gateway/pkg/identity"
)

// Tokens is what a client gets, as RFC 6749 names the fields.
type Tokens struct {
	// Access is the token for MCP requests.
	Access string `json:"access_token"`

	// Type is always `Bearer`.
	Type string `json:"token_type"`

	// ExpiresIn is how many seconds the access token works.
	ExpiresIn int `json:"expires_in"`

	// Refresh is the token for the next ones.
	Refresh string `json:"refresh_token"`

	// Scope is what the tokens allow.
	Scope string `json:"scope"`
}

// Access is what the shared state holds about an access token, under its
// digest. A replica reads it on every MCP request.
type Access struct {
	// Grant is the grant it belongs to.
	Grant string `json:"grant"`

	// Person is who it stands for.
	Person Person `json:"person"`

	// Server is the key of the one MCP server it is for.
	Server string `json:"server"`

	// Client is the client's name, for the record of a call.
	Client string `json:"client"`

	// Expires is when it stops working.
	Expires time.Time `json:"expires"`
}

const (
	grantCode    = "authorization_code"
	grantRefresh = "refresh_token"
)

func gone(text string) *Problem { return invalid(codeInvalidGrant, text) }

// Token answers a request at the token endpoint.
func (server *Server) Token(ctx context.Context, form url.Values) (Tokens, humane.Error) {
	switch form.Get("grant_type") {
	case grantCode:
		return server.exchange(ctx, form)
	case grantRefresh:
		return server.refresh(ctx, form)
	default:
		return Tokens{}, invalid(codeUnsupported, "The gateway knows the grant types `authorization_code` and `refresh_token`.")
	}
}

// exchange turns a code into the first tokens of a new grant.
func (server *Server) exchange(ctx context.Context, form url.Values) (Tokens, humane.Error) {
	code := form.Get(responseCode)
	if !strings.HasPrefix(code, codePrefix) {
		return Tokens{}, gone("The code is none of this gateway's.")
	}

	encoded, takeErr := server.values.Take(ctx, codeKey(code), true)
	if takeErr != nil {
		return Tokens{}, unavailable(takeErr)
	}

	if encoded == nil {
		// A code that comes twice was seen by somebody it wasn't for.
		// Whatever the first use led to is taken back.
		server.replayed(ctx, code)

		return Tokens{}, gone("The code was used already or is older than a minute.")
	}

	var granted grantedCode
	if decodeErr := json.Unmarshal(encoded, &granted); decodeErr != nil {
		return Tokens{}, gone("The code can't be read.")
	}

	if problem := proves(form, granted.Request); problem != nil {
		return Tokens{}, problem
	}

	now := server.clock().UTC()
	grant := Grant{
		ID: id.New(), Person: granted.Person, ClientID: granted.Request.Client.ID, ClientName: granted.Request.Client.Name,
		Server: granted.Request.Server, CreatedAt: now, UsedAt: now, ExpiresAt: now.Add(server.keep),
	}

	tokens, renewal := issue(now)

	if createErr := server.grants.StartGrant(ctx, grant, renewal); createErr != nil {
		return Tokens{}, unavailable(createErr)
	}

	if putErr := server.publish(ctx, grant, renewal, now); putErr != nil {
		return Tokens{}, unavailable(putErr)
	}

	// Without this the code only can't be used twice. With it, a second
	// use also ends what the first one got.
	_ = server.values.Put(ctx, usedKey(code), []byte(grant.ID), usedLifetime)

	return tokens, nil
}

// proves checks that whoever sends a code is the client it was made for:
// the same ID, the same redirect address, the same MCP server, and the
// secret whose digest came with the request.
func proves(form url.Values, request Request) *Problem {
	if form.Get("client_id") != request.Client.ID {
		return gone("The code was made for another client.")
	}

	if redirect := form.Get("redirect_uri"); redirect != "" && redirect != request.Redirect {
		return gone("`redirect_uri` is not the one the code was sent to.")
	}

	if resource := form.Get("resource"); resource != "" && canonical(resource) != canonical(request.Resource) {
		return invalid(codeInvalidTarget, "`resource` is not the MCP server the person said yes to.")
	}

	verifier := form.Get("code_verifier")
	if len(verifier) < 43 || len(verifier) > 128 {
		return gone("`code_verifier` is missing or has the wrong length.")
	}

	sum := sha256.Sum256([]byte(verifier))
	if subtle.ConstantTimeCompare([]byte(base64.RawURLEncoding.EncodeToString(sum[:])), []byte(request.Challenge)) != 1 {
		return gone("`code_verifier` doesn't fit the `code_challenge` of the request.")
	}

	return nil
}

// issue makes a pair of tokens and what is stored of them.
func issue(now time.Time) (Tokens, Renewal) {
	access, refresh := secret(AccessPrefix), secret(RefreshPrefix)

	return Tokens{Access: access, Type: "Bearer", ExpiresIn: int(AccessLifetime / time.Second), Refresh: refresh, Scope: Scope},
		Renewal{Refresh: digest(refresh), Access: digest(access), CreatedAt: now}
}

// publish puts an access token where the replicas find it.
func (server *Server) publish(ctx context.Context, grant Grant, renewal Renewal, now time.Time) humane.Error {
	lasts := min(AccessLifetime, grant.ExpiresAt.Sub(now))

	encoded, encodeErr := json.Marshal(Access{Grant: grant.ID, Person: grant.Person, Server: grant.Server, Client: grant.ClientName, Expires: now.Add(lasts)})
	if encodeErr != nil {
		return humane.Wrap(encodeErr, "The token could not be written.", "Try again.")
	}

	return server.values.Put(ctx, accessKey(renewal.Access), encoded, lasts)
}

// replayed ends the grant a code led to, if the gateway still knows it.
func (server *Server) replayed(ctx context.Context, code string) {
	grant, takeErr := server.values.Take(ctx, usedKey(code), true)
	if takeErr != nil || grant == nil {
		return
	}

	// Best effort: the grant also ends at the next renewal that fails.
	if _, _, dropErr := server.drop(ctx, string(grant), "", "", "a code was used twice"); dropErr != nil {
		return
	}
}

// refresh turns a refresh token into the next pair.
func (server *Server) refresh(ctx context.Context, form url.Values) (Tokens, humane.Error) {
	token := form.Get("refresh_token")
	if !strings.HasPrefix(token, RefreshPrefix) {
		return Tokens{}, gone("The refresh token is none of this gateway's.")
	}

	grant, renewal, found, findErr := server.grants.Renewal(ctx, digest(token))
	if findErr != nil {
		return Tokens{}, unavailable(findErr)
	}

	if !found {
		return Tokens{}, gone("The refresh token is unknown. The sign-in may have been ended.")
	}

	now := server.clock().UTC()

	if reason := server.over(form, grant, renewal, now); reason != "" {
		if _, _, dropErr := server.drop(ctx, grant.ID, "", "", reason); dropErr != nil {
			return Tokens{}, unavailable(dropErr)
		}

		return Tokens{}, gone("The sign-in has ended: " + reason + ".")
	}

	tokens, next := issue(now)

	if renewErr := server.grants.Renew(ctx, grant.ID, renewal.Refresh, next); renewErr != nil {
		return Tokens{}, unavailable(renewErr)
	}

	if putErr := server.publish(ctx, grant, next, now); putErr != nil {
		return Tokens{}, unavailable(putErr)
	}

	return tokens, nil
}

// over says why a grant ends at this renewal, or nothing if it goes on.
func (server *Server) over(form url.Values, grant Grant, renewal Renewal, now time.Time) string {
	switch {
	case !now.Before(grant.ExpiresAt):
		return "it is time to ask the person again"
	case !renewal.SupersededAt.IsZero() && now.Sub(renewal.SupersededAt) > RefreshGrace:
		// A token that was replaced long ago is in two hands, and the
		// gateway can't tell which is the client's.
		return "a refresh token was used a second time"
	case form.Get("client_id") != "" && form.Get("client_id") != grant.ClientID:
		return "another client sent the refresh token"
	}

	if _, blocked := server.blocked()[grant.Person.ID]; blocked {
		return "the account is blocked"
	}

	principal, applyErr := server.apply(grant.Person.Principal())
	if errors.Is(applyErr, identity.ErrDeactivated) || errors.Is(applyErr, identity.ErrNotProvisioned) {
		return "the identity provider no longer has the account"
	}

	if applyErr == nil && !server.allows(principal, grant.Server) {
		return "the person may no longer use the MCP server"
	}

	return ""
}

// drop deletes a grant and takes its access tokens from the replicas.
func (server *Server) drop(ctx context.Context, grant, user, actor, reason string) (Grant, bool, humane.Error) {
	removed, tokens, found, revokeErr := server.grants.EndGrant(ctx, grant, user)
	if revokeErr != nil || !found {
		return removed, found, revokeErr
	}

	for _, access := range tokens {
		if _, takeErr := server.values.Take(ctx, accessKey(access), true); takeErr != nil {
			return removed, true, humane.Wrap(takeErr, "The grant is deleted, and a token of it may work for up to an hour more.",
				"Disconnect the person on the Tools page under \"Stop access\" to close what they have open.")
		}
	}

	// Whoever ended it is the actor: the person themselves, an admin, or
	// the gateway, which the log shows as the person with the reason.
	server.record(ctx, v1alpha1.AuditEntry{
		At: server.clock().UTC(), Actor: cmp.Or(actor, removed.Person.ID), Action: ActionRevoke, Target: removed.Person.ID, TargetName: removed.Person.Name,
		Details: map[string]string{"server": removed.Server, "client": removed.ClientID, "program": removed.ClientName, "reason": reason},
	})

	return removed, true, nil
}

// Revoke ends the grant a token belongs to (RFC 7009). An unknown token
// is fine: the client wanted it gone, and it is.
func (server *Server) Revoke(ctx context.Context, token string) humane.Error {
	var grant string

	switch {
	case strings.HasPrefix(token, RefreshPrefix):
		found, _, known, findErr := server.grants.Renewal(ctx, digest(token))
		if findErr != nil || !known {
			return findErr
		}

		grant = found.ID
	case strings.HasPrefix(token, AccessPrefix):
		found, known, findErr := server.grants.GrantOfAccess(ctx, digest(token))
		if findErr != nil || !known {
			return findErr
		}

		grant = found
	default:
		return nil
	}

	_, _, dropErr := server.drop(ctx, grant, "", "", "the client signed out")

	return dropErr
}

// Grants lists what a person allowed.
func (server *Server) Grants(ctx context.Context, user string) ([]Grant, humane.Error) {
	return server.grants.GrantsOf(ctx, user, server.clock())
}

// End deletes a grant. With a user it has to be theirs. `actor` is who
// ended it, for the audit log. It reports false for a grant that isn't
// there.
func (server *Server) End(ctx context.Context, grant, user, actor, reason string) (Grant, bool, humane.Error) {
	return server.drop(ctx, grant, user, actor, reason)
}

// unavailable is the answer when the gateway's own storage failed. The
// client keeps its tokens and tries again.
func unavailable(cause humane.Error) humane.Error {
	return humane.Wrap(cause, "The gateway could not look at its tokens.", "Try again in a few seconds.")
}
