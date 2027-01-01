// Package anthropic exchanges an identity token of the platform the gateway
// runs on for a short-lived token of Anthropic, so that the gateway needs no
// API key. The identity token comes from Google, from Kubernetes, from the
// SPIFFE Workload API or from a mounted file.
//
// https://platform.claude.com/docs/en/manage-claude/workload-identity-federation
package anthropic

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/credential/refresh"
	"github.com/spechtlabs/ai-gateway/pkg/credential/rest"
)

const (
	// tokenURL is documented at
	// https://platform.claude.com/docs/en/manage-claude/wif-reference
	tokenURL = "https://api.anthropic.com/v1/oauth/token" //nolint:gosec // An address, not a secret.

	// Audience is what Anthropic expects in the identity token.
	// https://platform.claude.com/docs/en/manage-claude/wif-providers/gcp
	Audience = "https://api.anthropic.com"

	// grantType is JWT bearer, RFC 7523.
	grantType = "urn:ietf:params:oauth:grant-type:jwt-bearer"
)

// Identity returns an identity token for the audience that nobody has used
// before. Anthropic accepts each one only once.
type Identity func(ctx context.Context, audience string) (string, humane.Error)

// Federation says which rule to log in with.
type Federation struct {
	// Organization is the ID of the organization.
	Organization string `json:"organization_id"`

	// Rule is the ID of the federation rule, `fdrl_...`.
	Rule string `json:"federation_rule_id"`

	// ServiceAccount is who the token acts as, `svac_...`. It can be empty
	// if the rule allows one only.
	ServiceAccount string `json:"service_account_id,omitempty"`

	// Workspace is needed when the rule covers several, `wrkspc_...`.
	Workspace string `json:"workspace_id,omitempty"`
}

type settings struct {
	url   string
	clock func() time.Time
}

// Option configures New.
type Option func(*settings)

// WithTokenURL replaces Anthropic's public address.
func WithTokenURL(address string) Option {
	return func(settings *settings) { settings.url = strings.TrimSuffix(address, "/") }
}

// WithClock injects the clock.
func WithClock(clock func() time.Time) Option {
	return func(settings *settings) { settings.clock = clock }
}

// New returns a source of tokens. Send them as `Authorization: Bearer`.
func New(federation Federation, identity Identity, options ...Option) *refresh.Source {
	settings := &settings{url: tokenURL, clock: time.Now}
	for _, option := range options {
		option(settings)
	}

	client := rest.New()

	fetch := func(ctx context.Context, _ refresh.Key) (refresh.Token, humane.Error) {
		assertion, identityErr := identity(ctx, Audience)
		if identityErr != nil {
			return refresh.Token{}, humane.Wrap(identityErr, "There is no identity token for Anthropic.",
				"Check `workloadIdentity.identity` of the upstream, or use an API key.")
		}

		return exchange(ctx, client, settings, federation, assertion)
	}

	return refresh.New(fetch, refresh.WithClock(settings.clock)).Source(refresh.Key{
		Identity: federation.ServiceAccount, Tenant: federation.Organization + "/" + federation.Workspace, Audience: Audience, Scope: federation.Rule,
	})
}

func exchange(ctx context.Context, client *rest.Client, settings *settings, federation Federation, assertion string) (refresh.Token, humane.Error) {
	body, encodeErr := json.Marshal(struct {
		Federation

		GrantType string `json:"grant_type"`
		Assertion string `json:"assertion"`
	}{federation, grantType, assertion})
	if encodeErr != nil {
		return refresh.Token{}, humane.Wrap(encodeErr, "The login for Anthropic could not be encoded.", "Report this as a bug.")
	}

	var answer struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int64  `json:"expires_in"`
	}

	asked := settings.clock()

	askErr := client.JSON(ctx, rest.Request{
		Method: http.MethodPost, URL: settings.url, Header: http.Header{"Content-Type": {"application/json"}}, Body: body,
	}, &answer)
	if askErr != nil {
		return refresh.Token{}, humane.Wrap(askErr, "Anthropic refused the login.",
			"Open the authentication history of workload identity in the Claude Console, which names the check that failed.",
			"Check the IDs of the organization, the federation rule, the service account and the workspace.")
	}

	if answer.AccessToken == "" || answer.ExpiresIn <= 0 {
		return refresh.Token{}, humane.New("Anthropic's answer has no token.", "Try again.")
	}

	return refresh.Token{Value: answer.AccessToken, Expires: asked.Add(time.Duration(answer.ExpiresIn) * time.Second)}, nil
}
