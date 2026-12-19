// Package azure logs in to Microsoft Entra ID.
//
// It sends the one request that a federated login needs, and asks the Azure
// CLI on a developer's machine. The azidentity library does the same, but it
// keeps its own cache, which the gateway would have to fight to renew a token
// after a 401, and it brings a browser login and a keychain along.
package azure

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os/exec"
	"strings"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/credential"
	"github.com/spechtlabs/ai-gateway/pkg/credential/refresh"
	"github.com/spechtlabs/ai-gateway/pkg/credential/rest"
)

const (
	// loginURL is Entra's public address.
	loginURL = "https://login.microsoftonline.com"

	// Audience is what Entra expects in a token from another provider.
	// https://learn.microsoft.com/en-us/entra/workload-id/workload-identity-federation-create-trust
	Audience = "api://AzureADTokenExchange"

	// assertionType is documented at
	// https://learn.microsoft.com/en-us/entra/identity-platform/v2-oauth2-client-creds-grant-flow
	assertionType = "urn:ietf:params:oauth:client-assertion-type:jwt-bearer"

	// ScopeManagement is for the management API.
	ScopeManagement = "https://management.azure.com/.default"
)

// Run runs the Azure CLI and returns what it prints.
type Run func(ctx context.Context, arguments ...string) ([]byte, error)

// App is one identity in Entra.
type App struct {
	tenant string
	client string
	url    string
	clock  func() time.Time
	run    Run
	rest   *rest.Client
	cache  *refresh.Cache
}

// Option configures an App.
type Option func(*App)

// WithLoginURL replaces Entra's public address.
func WithLoginURL(address string) Option {
	return func(app *App) { app.url = strings.TrimSuffix(address, "/") }
}

// WithClock injects the clock.
func WithClock(clock func() time.Time) Option {
	return func(app *App) { app.clock = clock }
}

// WithRun replaces the call to the Azure CLI.
func WithRun(run Run) Option {
	return func(app *App) { app.run = run }
}

func newApp(tenant, client string, options []Option) *App {
	app := &App{tenant: tenant, client: client, url: loginURL, clock: time.Now, run: azureCLI, rest: rest.New()}
	for _, option := range options {
		option(app)
	}

	return app
}

// NewLocal uses the developer's own `az login`. The tenant can be empty.
func NewLocal(tenant string, options ...Option) *App {
	app := newApp(tenant, "", options)
	app.cache = refresh.New(app.askCLI, refresh.WithClock(app.clock))

	return app
}

// NewFederated logs in as the app with an identity token from Google, which
// the app has to trust as a federated credential.
func NewFederated(tenant, client string, identity credential.Source, options ...Option) *App {
	app := newApp(tenant, client, options)
	app.cache = refresh.New(func(ctx context.Context, key refresh.Key) (refresh.Token, humane.Error) {
		return app.exchange(ctx, key, identity)
	}, refresh.WithClock(app.clock))

	return app
}

// Token returns a source of tokens with the scope. Every scope has its own
// token.
func (app *App) Token(scope string) *refresh.Source {
	return app.cache.Source(refresh.Key{Identity: app.client, Tenant: app.tenant, Scope: scope})
}

func (app *App) exchange(ctx context.Context, key refresh.Key, identity credential.Source) (refresh.Token, humane.Error) {
	assertion, identityErr := identity.Token(ctx)
	if identityErr != nil {
		return refresh.Token{}, humane.Wrap(identityErr, "There is no identity token for Entra.",
			"Run the gateway with a Google service account, or remove `clientID` to use `az login`.")
	}

	form := url.Values{
		"grant_type": {"client_credentials"}, "client_id": {key.Identity}, "scope": {key.Scope},
		"client_assertion_type": {assertionType}, "client_assertion": {assertion},
	}

	var answer struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int64  `json:"expires_in"`
	}

	asked := app.clock()

	askErr := app.rest.JSON(ctx, rest.Request{
		Method: http.MethodPost, URL: app.url + "/" + url.PathEscape(key.Tenant) + "/oauth2/v2.0/token",
		Header: http.Header{"Content-Type": {"application/x-www-form-urlencoded"}}, Body: []byte(form.Encode()),
	}, &answer)
	if askErr != nil {
		return refresh.Token{}, humane.Wrap(askErr, "Entra refused the login.",
			"Check `tenantID` and `clientID`, and that the app has a federated credential for the gateway's service account.")
	}

	if answer.AccessToken == "" || answer.ExpiresIn <= 0 {
		return refresh.Token{}, humane.New("Entra's answer has no token.", "Try again.")
	}

	return refresh.Token{Value: answer.AccessToken, Expires: asked.Add(time.Duration(answer.ExpiresIn) * time.Second)}, nil
}

func (app *App) askCLI(ctx context.Context, key refresh.Key) (refresh.Token, humane.Error) {
	const advice = "Run `az login`, or set `tenantID` and `clientID` for the upstream."

	arguments := []string{"account", "get-access-token", "--scope", key.Scope, "--output", "json"}
	if key.Tenant != "" {
		arguments = append(arguments, "--tenant", key.Tenant)
	}

	output, runErr := app.run(ctx, arguments...)
	if runErr != nil {
		return refresh.Token{}, humane.Wrap(runErr, "The Azure CLI returned no token.", advice)
	}

	// `expires_on` is in seconds. `expiresOn` next to it has no time zone.
	// https://learn.microsoft.com/en-us/cli/azure/account#az-account-get-access-token
	var answer struct {
		AccessToken string `json:"accessToken"`
		ExpiresOn   int64  `json:"expires_on"`
	}
	if decodeErr := json.Unmarshal(output, &answer); decodeErr != nil || answer.AccessToken == "" || answer.ExpiresOn == 0 {
		return refresh.Token{}, humane.New("The answer of the Azure CLI can't be read.", "Update the Azure CLI to version 2.54 or later.")
	}

	return refresh.Token{Value: answer.AccessToken, Expires: time.Unix(answer.ExpiresOn, 0)}, nil
}

// azureCLI leaves the output of a failed command out of the error, because it
// can name accounts.
func azureCLI(ctx context.Context, arguments ...string) ([]byte, error) {
	output, runErr := exec.CommandContext(ctx, "az", arguments...).Output() //nolint:gosec // The arguments come from the configuration.
	if runErr != nil {
		if exit, isExit := errors.AsType[*exec.ExitError](runErr); isExit {
			return nil, humane.New("`az` failed with "+exit.String()+".", "Run `az login`.")
		}

		return nil, humane.Wrap(runErr, "`az` could not be started.", "Install the Azure CLI.")
	}

	return output, nil
}
