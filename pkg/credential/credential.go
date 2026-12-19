// Package credential fetches the logins for providers. Nothing else in the
// gateway keeps one.
//
//	credential.go  the Source and Login interfaces
//	header.go      logins that are one header
//	static/        reads secrets from the environment or a file
//	refresh/       keeps tokens that expire, and renews them in time
//	google/        Google identities, Secret Manager and Cloud KMS
//	aws/           AWS roles and request signing
//	azure/         Entra tokens
//	anthropic/     Anthropic's workload identity federation
//	oracle/        Oracle Cloud request signing
//	resolver/      turns a reference from the configuration into a Source
package credential

import (
	"context"
	"net/http"

	humane "github.com/sierrasoftworks/humane-errors-go"
)

// Source returns the current credential of one upstream.
type Source interface {
	// Token returns the secret. Never log it.
	Token(ctx context.Context) (string, humane.Error)
}

// Invalidator is a Source that can drop a token before it expires.
type Invalidator interface {
	// Invalidate drops the token if it is still the current one, so that
	// many rejected requests cause one refresh. It reports whether the next
	// call can return another token.
	Invalidate(token string) bool
}

// Login adds the gateway's login to a request. It is asked again for every
// attempt, and never hands the secret out.
type Login interface {
	// Apply sets the headers. The body is the one the request will carry,
	// because some providers want it signed.
	Apply(ctx context.Context, request *http.Request, body []byte) humane.Error

	// Renew is told about every answer. It reports whether the provider
	// rejected the login and a second attempt would use a new one.
	Renew(request *http.Request, status int, header http.Header) bool
}
