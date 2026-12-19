package v1alpha1

// Discovery is what a program needs to know to use a gateway, given nothing
// but its address. The gateway serves the addresses and the sign-in at
// `/.well-known/ai-gateway` to anyone, because a program reads them before
// it can sign in. Everything else, and above all the list of models, is only
// for people who signed in.
type Discovery struct {
	// Gateway is the address for requests to models.
	Gateway string `json:"gateway"`

	// Dashboard is the address of the web UI and the admin API.
	Dashboard string `json:"dashboard,omitempty"`

	// SignIn says how to get a token. It is missing when the operator
	// didn't configure an app for programs.
	SignIn *DiscoverySignIn `json:"signIn,omitempty"`

	// Formats are the API formats the gateway serves: `messages`,
	// `responses` and `chat`. Only people who signed in get them.
	Formats []string `json:"formats,omitempty"`

	// Version is the gateway's release. Only people who signed in get it.
	Version string `json:"version,omitempty"`
}

// DiscoverySignIn is a public app at the company's sign-in.
type DiscoverySignIn struct {
	// Issuer is the address of the OIDC issuer.
	Issuer string `json:"issuer"`

	// ClientID identifies the app. It is not a secret.
	ClientID string `json:"clientId"`

	// Scopes are what to request.
	Scopes []string `json:"scopes"`

	// Token is the token the gateway wants: `access` or `id`.
	Token string `json:"token"`
}
