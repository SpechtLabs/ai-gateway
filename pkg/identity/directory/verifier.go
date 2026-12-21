package directory

import (
	"context"
	"slices"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/identity"
)

// Create says who gets in without having been provisioned.
type Create string

const (
	// CreateSignIn lets in everyone with a valid token.
	CreateSignIn Create = "signIn"

	// CreateProvisioned lets in only people the identity provider sent.
	CreateProvisioned Create = "provisioned"
)

// Settings say how the directory is applied.
type Settings struct {
	// Issuer is the configured name of the issuer whose users the directory
	// holds. Callers of other issuers pass untouched.
	Issuer string

	// Create is CreateSignIn unless set.
	Create Create

	// ServiceAccounts get in without being provisioned: applications and
	// CI jobs, which no identity provider sends as users. Each is an ID,
	// an ID without the issuer, or a sign-in name.
	ServiceAccounts []string
}

// Verifier checks tokens with another verifier and then adds what the
// directory knows: the groups of the caller, and whether the identity
// provider disabled or deleted them.
type Verifier struct {
	inner    identity.Verifier
	book     *Book
	settings Settings
}

var _ identity.Verifier = (*Verifier)(nil)

// NewVerifier returns a verifier that asks the book about every caller.
func NewVerifier(inner identity.Verifier, book *Book, settings Settings) *Verifier {
	if settings.Create == "" {
		settings.Create = CreateSignIn
	}

	return &Verifier{inner: inner, book: book, settings: settings}
}

// Verify implements identity.Verifier.
func (verifier *Verifier) Verify(ctx context.Context, token string) (identity.Principal, humane.Error) {
	principal, verifyErr := verifier.inner.Verify(ctx, token)
	if verifyErr != nil {
		return identity.Principal{}, verifyErr
	}

	return verifier.Apply(principal)
}

// who is all that is returned of a caller who is refused: the ID and the
// name, so that the refusal can be recorded for them, and no group that
// could let them in anywhere.
func who(principal identity.Principal) identity.Principal {
	return identity.Principal{ID: principal.ID, Name: principal.Name, Issuer: principal.Issuer}
}

// join adds the groups of the directory to a caller. A name the token has as
// well goes on counting as the token's.
func join(principal identity.Principal, entry Entry) identity.Principal {
	named := slices.Clone(principal.Named)

	for _, name := range entry.Named {
		if !slices.Contains(principal.Groups, name) {
			named = append(named, name)
		}
	}

	principal.Named = named
	principal.Groups = slices.Concat(principal.Groups, entry.Groups)
	slices.Sort(principal.Groups)
	principal.Groups = slices.Compact(principal.Groups)

	return principal
}

// Apply does to a caller who is already known what Verify does after the
// token is checked. A session that outlives its token uses it.
func (verifier *Verifier) Apply(principal identity.Principal) (identity.Principal, humane.Error) {
	if principal.Issuer != verifier.settings.Issuer {
		return principal, nil
	}

	entry, provisioned := verifier.book.Find(principal)

	switch {
	case provisioned && entry.Deleted:
		return who(principal), refuse(identity.ErrDeactivated, "Your account was removed.",
			"Ask an administrator to assign you to the gateway in the identity provider again.")
	case provisioned && entry.Inactive:
		return who(principal), refuse(identity.ErrDeactivated, "Your account is disabled.",
			"Ask an administrator to enable it or to assign you to the gateway in the identity provider.")
	case provisioned:
		return join(principal, entry), nil
	case verifier.settings.Create == CreateProvisioned && !slices.ContainsFunc(verifier.settings.ServiceAccounts, principal.Is):
		return who(principal), refuse(identity.ErrNotProvisioned, "Your account isn't set up for this gateway.",
			"Ask an administrator to assign you to the gateway in the identity provider. It can take up to 40 minutes until that arrives here.")
	default:
		return principal, nil
	}
}

// refuse returns an error callers can tell apart with errors.Is.
func refuse(kind humane.Error, message string, advice ...string) humane.Error {
	return humane.Wrap(kind, message, advice...)
}
