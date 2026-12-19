// Package google logs in as the Google service account the gateway runs as.
// Every other cloud accepts its identity token instead of a stored key.
//
//	google.go    identity tokens and access tokens
//	secrets.go   reads Secret Manager
//	kms.go       decrypts with Cloud KMS
//
// It talks plain REST. The client libraries of Google Cloud would add gRPC
// and hundreds of packages for four requests.
package google

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"golang.org/x/oauth2/google"

	"github.com/spechtlabs/ai-gateway/pkg/credential/refresh"
	"github.com/spechtlabs/ai-gateway/pkg/credential/rest"
)

const (
	// metadataURL is the metadata server of Cloud Run, GKE and Compute
	// Engine.
	// https://cloud.google.com/run/docs/securing/service-identity
	metadataURL = "http://metadata.google.internal"

	// identityPath returns a signed identity token.
	identityPath = "/computeMetadata/v1/instance/service-accounts/default/identity"

	// ScopeCloudPlatform allows every API the service account may use.
	ScopeCloudPlatform = "https://www.googleapis.com/auth/cloud-platform"

	// ScopeSQLLogin allows signing in to a Cloud SQL database.
	ScopeSQLLogin = "https://www.googleapis.com/auth/sqlservice.login"

	adviceIdentity = "Run the gateway on Google Cloud with a service account. A developer's own login can't issue identity tokens, so use the provider's local login there."
)

// AccessTokens asks for an access token with the scope.
type AccessTokens func(ctx context.Context, scope string) (refresh.Token, humane.Error)

// Account is the service account the gateway runs as.
type Account struct {
	metadata     string
	rest         *rest.Client
	accessTokens AccessTokens
	options      []refresh.Option

	identity *refresh.Cache
	access   *refresh.Cache
}

// Option configures an Account.
type Option func(*Account)

// WithMetadataURL replaces the address of the metadata server.
func WithMetadataURL(address string) Option {
	return func(account *Account) { account.metadata = strings.TrimSuffix(address, "/") }
}

// WithAccessTokens replaces the application default credentials.
func WithAccessTokens(fetch AccessTokens) Option {
	return func(account *Account) { account.accessTokens = fetch }
}

// WithRefresh configures how tokens are kept.
func WithRefresh(options ...refresh.Option) Option {
	return func(account *Account) { account.options = options }
}

// New returns the account. Nothing is asked before the first token.
func New(options ...Option) *Account {
	account := &Account{metadata: metadataURL, rest: rest.New(), accessTokens: defaultCredentials}
	for _, option := range options {
		option(account)
	}

	account.identity = refresh.New(account.fetchIdentity, account.options...)
	account.access = refresh.New(func(ctx context.Context, key refresh.Key) (refresh.Token, humane.Error) {
		return account.accessTokens(ctx, key.Scope)
	}, account.options...)

	return account
}

// IdentityToken returns a source of identity tokens for the audience.
func (account *Account) IdentityToken(audience string) *refresh.Source {
	return account.identity.Source(refresh.Key{Audience: audience})
}

// AccessToken returns a source of access tokens with the scope.
func (account *Account) AccessToken(scope string) *refresh.Source {
	return account.access.Source(refresh.Key{Scope: scope})
}

// FreshIdentityToken asks for an identity token that nobody has used yet. An
// exchange that accepts a token only once needs it.
func (account *Account) FreshIdentityToken(ctx context.Context, audience string) (string, humane.Error) {
	token, tokenErr := account.fetchIdentity(ctx, refresh.Key{Audience: audience})

	return token.Value, tokenErr
}

func (account *Account) fetchIdentity(ctx context.Context, key refresh.Key) (refresh.Token, humane.Error) {
	query := url.Values{"audience": {key.Audience}, "format": {"full"}}

	content, askErr := account.rest.Bytes(ctx, rest.Request{
		URL:    account.metadata + identityPath + "?" + query.Encode(),
		Header: http.Header{"Metadata-Flavor": {"Google"}},
	})
	if askErr != nil {
		return refresh.Token{}, humane.Wrap(askErr, "Google issued no identity token.", adviceIdentity)
	}

	token := strings.TrimSpace(string(content))

	expires, readable := expiry(token)
	if !readable {
		return refresh.Token{}, humane.New("The metadata server's answer is not an identity token.", adviceIdentity)
	}

	return refresh.Token{Value: token, Expires: expires}, nil
}

// expiry reads the end of a JWT. The token is ours and the receiver verifies
// it, so the signature doesn't matter here.
func expiry(token string) (time.Time, bool) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return time.Time{}, false
	}

	payload, decodeErr := base64.RawURLEncoding.DecodeString(parts[1])
	if decodeErr != nil {
		return time.Time{}, false
	}

	var claims struct {
		Expires int64 `json:"exp"`
	}
	if jsonErr := json.Unmarshal(payload, &claims); jsonErr != nil || claims.Expires == 0 {
		return time.Time{}, false
	}

	return time.Unix(claims.Expires, 0), true
}

// defaultCredentials uses the application default credentials: the service
// account on Google Cloud, and `gcloud auth application-default login` on a
// developer's machine.
func defaultCredentials(ctx context.Context, scope string) (refresh.Token, humane.Error) {
	const advice = "Run `gcloud auth application-default login`, or run the gateway on Google Cloud."

	found, findErr := google.FindDefaultCredentials(ctx, scope)
	if findErr != nil {
		return refresh.Token{}, humane.Wrap(findErr, "There are no Google credentials.", advice)
	}

	token, tokenErr := found.TokenSource.Token()
	if tokenErr != nil {
		return refresh.Token{}, humane.Wrap(tokenErr, "Google issued no access token.", advice)
	}

	return refresh.Token{Value: token.AccessToken, Expires: token.Expiry}, nil
}
