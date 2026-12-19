// Package identity says who is calling.
//
//	identity.go  the Principal and the Verifier interface
//	jwt/         verifies tokens of OIDC issuers
//	client/      recognizes the client program and its session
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

// Principal is an authenticated caller.
type Principal struct {
	// ID identifies the caller for good, as `issuer:user`.
	ID string

	// Name is for people only. It can change.
	Name string

	// Issuer is the configured name of the issuer.
	Issuer string

	// Groups come from the token and the issuer's configuration.
	Groups []string
}

// InAny reports whether the caller is in at least one of the groups.
func (principal Principal) InAny(groups []string) bool {
	return slices.ContainsFunc(groups, func(group string) bool {
		return slices.Contains(principal.Groups, group)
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
