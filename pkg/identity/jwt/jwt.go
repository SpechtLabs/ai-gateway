// Package jwt verifies the tokens of the configured OIDC issuers, with
// signing keys it keeps in memory.
package jwt

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/identity"
)

// clockSkew is how far the clock of a machine that signs its own tokens may
// be ahead.
const clockSkew = time.Minute

// Clock tells the time.
type Clock func() time.Time

// Verifier checks tokens against the configured issuers.
type Verifier struct {
	issuers map[string]*issuer
	clock   Clock
}

var _ identity.Verifier = (*Verifier)(nil)

// Option configures a Verifier.
type Option func(*Verifier)

// WithClock injects the clock.
func WithClock(clock Clock) Option {
	return func(verifier *Verifier) { verifier.clock = clock }
}

// New returns a verifier for the issuers. It fetches their keys on first use.
func New(issuers []config.Issuer, options ...Option) *Verifier {
	verifier := &Verifier{issuers: map[string]*issuer{}, clock: time.Now}
	for _, option := range options {
		option(verifier)
	}

	for _, settings := range issuers {
		verifier.issuers[settings.Issuer] = newIssuer(settings, verifier.clock)
	}

	return verifier
}

// Verify implements identity.Verifier.
func (verifier *Verifier) Verify(ctx context.Context, token string) (identity.Principal, humane.Error) {
	claimed, claimedErr := unverifiedIssuer(token)
	if claimedErr != nil {
		return identity.Principal{}, claimedErr
	}

	trusted, known := verifier.issuers[claimed]
	if !known {
		return identity.Principal{}, humane.New(fmt.Sprintf("Tokens from %q are not accepted here.", claimed),
			"Sign in with `aigw login`.")
	}

	checker, checkerErr := trusted.checker(ctx)
	if checkerErr != nil {
		return identity.Principal{}, checkerErr
	}

	verified, verifyErr := checker.Verify(ctx, token)
	if verifyErr != nil {
		return identity.Principal{}, describe(verifyErr)
	}

	return trusted.principal(verified, verifier.clock())
}

// describe explains why a token was refused.
func describe(verifyErr error) humane.Error {
	if expired, isExpired := errors.AsType[*oidc.TokenExpiredError](verifyErr); isExpired && expired.Expiry.Unix() <= 0 {
		return humane.Wrap(verifyErr, "Your token doesn't say when it ends.", "Send the claim `exp` with a time a few minutes after the token was signed, in seconds.")
	}

	if expired, isExpired := errors.AsType[*oidc.TokenExpiredError](verifyErr); isExpired {
		return humane.Wrap(verifyErr, fmt.Sprintf("Your token expired at %s.", expired.Expiry.UTC().Format(time.RFC3339)),
			"Get a new one with `aigw token`.")
	}

	if isFetchFailure(verifyErr) {
		return unreachable(verifyErr)
	}

	return humane.Wrap(verifyErr, "Your token could not be verified.", "Get a new one with `aigw token`.")
}

// unverifiedIssuer reads the issuer, only to choose the keys to verify with.
func unverifiedIssuer(token string) (string, humane.Error) {
	advice := "Send the token from `aigw token` as `Authorization: Bearer <token>`. API keys don't work here."

	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return "", humane.New("The credential is not a JWT.", advice)
	}

	payload, decodeErr := base64.RawURLEncoding.DecodeString(parts[1])
	if decodeErr != nil {
		return "", humane.Wrap(decodeErr, "The credential is not a JWT.", advice)
	}

	var claims struct {
		Issuer string `json:"iss"`
	}
	if parseErr := json.Unmarshal(payload, &claims); parseErr != nil {
		return "", humane.Wrap(parseErr, "The credential is not a JWT.", advice)
	}

	return claims.Issuer, nil
}

// principal checks what go-oidc doesn't and reads the caller.
func (issuer *issuer) principal(token *oidc.IDToken, now time.Time) (identity.Principal, humane.Error) {
	settings := issuer.settings

	if !slices.ContainsFunc(token.Audience, func(audience string) bool { return slices.Contains(settings.Audiences, audience) }) {
		return identity.Principal{}, humane.New("Your token was issued for another application.", "Get a new one with `aigw token`.")
	}

	if ageErr := issuer.fresh(token, now); ageErr != nil {
		return identity.Principal{}, ageErr
	}

	if settings.MaxTokenAge > 0 && now.Sub(token.IssuedAt) > settings.MaxTokenAge {
		return identity.Principal{}, humane.New(fmt.Sprintf("Your token is older than %s.", settings.MaxTokenAge), "Get a new one with `aigw token`.")
	}

	var claims map[string]any
	if claimsErr := token.Claims(&claims); claimsErr != nil {
		return identity.Principal{}, humane.Wrap(claimsErr, "The claims of your token can't be read.", "Get a new one with `aigw token`.")
	}

	for name, want := range settings.Match {
		if text(claims[name]) != want {
			return identity.Principal{}, humane.New(fmt.Sprintf("Your token has the wrong value in the claim %q.", name),
				"Ask an administrator which accounts may use this gateway.")
		}
	}

	user := text(claims[settings.UserClaim])
	if user == "" {
		return identity.Principal{}, humane.New(fmt.Sprintf("Your token has no claim %q.", settings.UserClaim),
			"Ask an administrator to add it to the tokens.")
	}

	groups := slices.Concat(settings.Groups, list(claims[settings.GroupsClaim]))
	slices.Sort(groups)

	return identity.Principal{
		ID:     settings.Name + ":" + user,
		Name:   text(claims[settings.NameClaim]),
		Issuer: settings.Name,
		Groups: slices.Compact(groups),
	}, nil
}

// fresh checks when a token was issued, where its age counts. A token
// without the claim `iat` has no age, and one of a machine that signs its
// own must not be from the future: its expiry is whatever the machine
// wrote, so the age is the only limit the gateway sets.
func (issuer *issuer) fresh(token *oidc.IDToken, now time.Time) humane.Error {
	settings := issuer.settings
	if settings.MaxTokenAge <= 0 {
		return nil
	}

	if token.IssuedAt.IsZero() || token.IssuedAt.Unix() <= 0 {
		return humane.New("Your token doesn't say when it was issued.", "Send the claim `iat` with the time the token was signed, in seconds.")
	}

	if settings.OwnKeys() && token.IssuedAt.Sub(now) > clockSkew {
		return humane.New("Your token says it was issued in the future.", "Set `iat` to the time the token is signed, and check the clock of the machine that signs it.")
	}

	return nil
}

// text returns a claim as a string. Numbers count, because some issuers use
// them as IDs.
func text(claim any) string {
	switch value := claim.(type) {
	case string:
		return value
	case float64:
		return fmt.Sprintf("%.0f", value)
	default:
		return ""
	}
}

// list returns a claim that holds one or more strings.
func list(claim any) []string {
	switch value := claim.(type) {
	case string:
		return []string{value}
	case []any:
		items := make([]string, 0, len(value))
		for _, item := range value {
			if name, isText := item.(string); isText {
				items = append(items, name)
			}
		}

		return items
	default:
		return nil
	}
}
