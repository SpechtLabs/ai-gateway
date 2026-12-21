// Package identity says who is calling.
//
//	identity.go  the Principal and the Verifier interface
//	jwt/         verifies tokens of OIDC issuers
//	client/      recognizes the client program and its session
//	directory/   the users and groups an identity provider sent by SCIM
//	scim/        the SCIM server the identity provider sends them to
//	login/       signs a person in on the command line
//	mocks/       a hand-written Verifier for tests
package identity

import (
	"context"
	"slices"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"
)

// ErrIssuerUnreachable means that a token could not be checked at all. The
// token may be fine, so the caller should try again instead of signing in.
var ErrIssuerUnreachable = humane.New("The issuer can't be reached.", "Try again in a few seconds.")

// ErrDeactivated means that the token is fine and the identity provider
// disabled or deleted the account. Signing in again doesn't help.
var ErrDeactivated = humane.New("The account is disabled.", "Ask an administrator to enable it in the identity provider.")

// ErrNotProvisioned means that the token is fine and the identity provider
// never sent the account, on a gateway that lets in only those it sent.
var ErrNotProvisioned = humane.New("The account isn't provisioned.", "Ask an administrator to assign you to the gateway in the identity provider.")

// Principal is an authenticated caller.
type Principal struct {
	// ID identifies the caller for good, as `issuer:user`.
	ID string

	// Name is for people only. It can change.
	Name string

	// Issuer is the configured name of the issuer.
	Issuer string

	// Groups come from the token and the issuer's configuration, and from
	// the directory if an identity provider sends one.
	Groups []string

	// Named are those of the Groups the caller has only because a group of
	// the directory has this display name. They count for models, budgets
	// and policies. They give no role in the gateway: whoever may name a
	// group at the identity provider would hand out that role.
	Named []string
}

// InAny reports whether the caller is in at least one of the groups.
func (principal Principal) InAny(groups []string) bool {
	return slices.ContainsFunc(groups, func(group string) bool {
		return slices.Contains(principal.Groups, group)
	})
}

// HasRole reports whether one of the groups gives the caller a role in the
// gateway, such as that of an admin. A group of the directory does so by its
// ID only, and a group of the token by its name. See Named.
func (principal Principal) HasRole(groups []string) bool {
	return slices.ContainsFunc(groups, func(group string) bool {
		return slices.Contains(principal.Groups, group) && !slices.Contains(principal.Named, group)
	})
}

// Is reports whether a name from the configuration means this person: their
// ID, the ID without the issuer, or the sign-in name.
func (principal Principal) Is(name string) bool {
	_, short, _ := strings.Cut(principal.ID, ":")

	return name == principal.ID || name == short || (principal.Name != "" && strings.EqualFold(name, principal.Name))
}

// Verifier checks a bearer token.
type Verifier interface {
	// Verify returns the caller a token belongs to. The error's message is
	// safe to show to the caller.
	Verify(ctx context.Context, token string) (Principal, humane.Error)
}
