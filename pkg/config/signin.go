package config

import (
	"cmp"
	"net/url"
	"slices"
	"strings"
)

// GatewayURL is the address people's programs use: `clients.gateway`, or
// without it `server.publicURL`.
func (config *Config) GatewayURL() string {
	return cmp.Or(config.Clients.Gateway, config.Server.PublicURL)
}

// DashboardURL is the address people open in the browser: `admin.publicURL`,
// or without it the address of the gateway, for deployments where a proxy
// serves both under one name.
func (config *Config) DashboardURL() string {
	return cmp.Or(config.Admin.PublicURL, config.GatewayURL())
}

// PathPrefix is the path of DashboardURL without a slash at the end, such as
// `/aigw`. It is empty for a gateway with an address of its own. A proxy takes
// it away, so no route here has it, and every address sent to a browser does.
func (config *Config) PathPrefix() string {
	address, parseErr := url.Parse(config.DashboardURL())
	if parseErr != nil {
		return ""
	}

	return strings.TrimRight(address.Path, "/")
}

// SignIn is the app the web UI signs in with. What `auth.login` leaves out
// comes from the first issuer: its name, and its first audience as the
// client ID. A deployment with one issuer and one app names them once.
func (config *Config) SignIn() Login {
	app := config.Auth.Login
	if len(config.Auth.Issuers) == 0 {
		return app
	}

	app.Issuer = cmp.Or(config.issuerName(app.Issuer), config.Auth.Issuers[0].Name)

	if app.ClientID == "" {
		app.ClientID = config.firstAudience(app.Issuer)
	}

	return app
}

// ClientSignIn is the app `aigw login` signs in with. What `auth.cli` leaves
// out comes from SignIn, so that one app can serve the browser and the
// command line.
func (config *Config) ClientSignIn() ClientLogin {
	app, browser := config.Auth.CLI, config.SignIn()

	app.Issuer = cmp.Or(config.issuerName(app.Issuer), browser.Issuer)

	if app.ClientID == "" && app.Issuer == browser.Issuer {
		app.ClientID = browser.ClientID
	}

	if app.ClientID == "" {
		app.ClientID = config.firstAudience(app.Issuer)
	}

	return app
}

// IssuerURL returns the address of the issuer with the name.
func (config *Config) IssuerURL(name string) string {
	position := slices.IndexFunc(config.Auth.Issuers, func(issuer Issuer) bool { return issuer.Name == name })
	if position < 0 {
		return ""
	}

	return config.Auth.Issuers[position].Issuer
}

// issuerName finds an issuer by its name or its address and returns the
// name. An unknown reference comes back unchanged, for Validate to report.
func (config *Config) issuerName(reference string) string {
	for _, issuer := range config.Auth.Issuers {
		if reference == issuer.Name || (reference != "" && reference == issuer.Issuer) {
			return issuer.Name
		}
	}

	return reference
}

func (config *Config) firstAudience(name string) string {
	position := slices.IndexFunc(config.Auth.Issuers, func(issuer Issuer) bool { return issuer.Name == name })
	if position < 0 || len(config.Auth.Issuers[position].Audiences) == 0 {
		return ""
	}

	return config.Auth.Issuers[position].Audiences[0]
}
