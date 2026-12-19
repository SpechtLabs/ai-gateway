package app

import (
	"os"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/clients/codex"
	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
)

// defaultScopes are what a program asks for when the operator names none.
// `offline_access` keeps people signed in.
var defaultScopes = []string{"openid", "email", "profile", "offline_access"}

// discoveryOf describes the gateway for programs that know only its
// address. It holds nothing secret: a client ID of a public app isn't one.
func discoveryOf(settings *config.Config, version string) v1alpha1.Discovery {
	document := v1alpha1.Discovery{
		Gateway:   settings.GatewayURL(),
		Dashboard: settings.DashboardURL(),
		Formats:   []string{string(protocol.FormatMessages), string(protocol.FormatResponses), string(protocol.FormatChat)},
		Version:   version,
	}

	app := settings.ClientSignIn()

	issuer := settings.IssuerURL(app.Issuer)
	if app.ClientID == "" || issuer == "" {
		return document
	}

	document.SignIn = &v1alpha1.DiscoverySignIn{Issuer: issuer, ClientID: app.ClientID, Scopes: app.Scopes, Token: app.Token}

	if len(app.Scopes) == 0 {
		document.SignIn.Scopes = defaultScopes
	}

	if app.Token == "" {
		document.SignIn.Token = "access"
	}

	return document
}

// codexCatalog reads OpenAI's model file if the operator supplied one.
func codexCatalog(settings *config.Config) (*codex.Catalog, humane.Error) {
	if settings.Clients.Codex.Catalog == "" {
		return codex.New(nil)
	}

	content, readErr := os.ReadFile(settings.Clients.Codex.Catalog)
	if readErr != nil {
		return nil, humane.Wrap(readErr, "The file of `clients.codex.catalog` can't be read.", "Check the path, or remove the setting.")
	}

	return codex.New(content)
}
