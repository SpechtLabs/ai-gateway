// Package resolver turns a reference from the configuration into a source of
// credentials. These schemes exist:
//
//	env://NAME                       an environment variable
//	file:///path                     a mounted file
//	gcp-sm://project/name[/version]  Google Secret Manager
//	gcp-iam://                       sign-in to Cloud SQL or Memorystore as the service account
//	gcp-id://audience                a Google identity token
//	anthropic-wif://organization/rule[?serviceAccount=svac_...&workspace=wrkspc_...&identity=google]
//	azure://[tenant/client]?scope=https://...  Entra, or `az login` without a client
package resolver

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"sync"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/credential"
	"github.com/spechtlabs/ai-gateway/pkg/credential/anthropic"
	"github.com/spechtlabs/ai-gateway/pkg/credential/azure"
	"github.com/spechtlabs/ai-gateway/pkg/credential/google"
	"github.com/spechtlabs/ai-gateway/pkg/credential/kubernetes"
	"github.com/spechtlabs/ai-gateway/pkg/credential/spiffe"
	"github.com/spechtlabs/ai-gateway/pkg/credential/static"
)

// PlatformSignIn is the reference that stands for the identity of the
// platform instead of a secret. A database takes it as the password.
const PlatformSignIn = "gcp-iam://"

// Where the identity token for Anthropic comes from.
const (
	// IdentityGoogle is the Google service account the gateway runs as.
	IdentityGoogle = "google"

	// IdentityKubernetes is the service account of the gateway's pod.
	IdentityKubernetes = "kubernetes"

	// IdentitySPIFFE is the workload the SPIFFE agent sees the gateway as.
	IdentitySPIFFE = "spiffe"

	// identityFile starts a reference to a token that something else
	// writes and replaces, such as a projected volume.
	identityFile = "file://"
)

// Resolver knows every scheme.
type Resolver struct {
	account          *google.Account
	cluster          *kubernetes.Account
	workload         *spiffe.Workload
	secrets          *google.Secrets
	lookup           static.Lookup
	anthropicOptions []anthropic.Option
	azureOptions     []azure.Option

	mutex     sync.Mutex
	federated map[federatedKey]credential.Source
}

// federatedKey is one login at Anthropic.
type federatedKey struct {
	federation anthropic.Federation
	identity   string
}

// Option configures a Resolver.
type Option func(*Resolver)

// WithSecrets replaces the reader of Secret Manager.
func WithSecrets(secrets *google.Secrets) Option {
	return func(resolver *Resolver) { resolver.secrets = secrets }
}

// WithAnthropic configures logins at Anthropic.
func WithAnthropic(options ...anthropic.Option) Option {
	return func(resolver *Resolver) { resolver.anthropicOptions = options }
}

// WithKubernetes replaces the service account of the gateway's pod.
func WithKubernetes(cluster *kubernetes.Account) Option {
	return func(resolver *Resolver) { resolver.cluster = cluster }
}

// WithSPIFFE replaces the workload the SPIFFE agent sees.
func WithSPIFFE(workload *spiffe.Workload) Option {
	return func(resolver *Resolver) { resolver.workload = workload }
}

// WithAzure configures logins at Entra.
func WithAzure(options ...azure.Option) Option {
	return func(resolver *Resolver) { resolver.azureOptions = options }
}

// New returns a resolver that reads environment variables with lookup, and
// logs in to other clouds as the Google account.
func New(lookup static.Lookup, account *google.Account, options ...Option) *Resolver {
	resolver := &Resolver{lookup: lookup, account: account, federated: map[federatedKey]credential.Source{}}
	for _, option := range options {
		option(resolver)
	}

	if resolver.cluster == nil {
		resolver.cluster = kubernetes.New(lookup)
	}

	if resolver.workload == nil {
		resolver.workload = spiffe.New(lookup)
	}

	if resolver.secrets == nil {
		resolver.secrets = google.NewSecrets(account.AccessToken(google.ScopeCloudPlatform))
	}

	return resolver
}

// Source returns the source for a reference. It only checks how the
// reference is written. The first Token call reads the secret.
func (resolver *Resolver) Source(reference string) (credential.Source, humane.Error) {
	scheme, rest, hasScheme := strings.Cut(reference, "://")
	if !hasScheme {
		return nil, unknownScheme()
	}

	switch scheme {
	case "env", "file":
		return static.New(reference, resolver.lookup), nil
	case "gcp-sm":
		return resolver.secret(rest)
	case "gcp-iam":
		return resolver.account.AccessToken(google.ScopeSQLLogin), nil
	case "gcp-id":
		if rest == "" {
			return nil, malformed(scheme, "gcp-id://audience")
		}

		return resolver.account.IdentityToken(rest), nil
	case "anthropic-wif":
		return resolver.anthropic(rest)
	case "azure":
		return resolver.azure(rest)
	default:
		return nil, unknownScheme()
	}
}

// Memorystore returns the source for the password of Redis. It is Source,
// except that PlatformSignIn gives a token Memorystore accepts: the one for
// Cloud SQL has a scope that is of no use there.
func (resolver *Resolver) Memorystore(reference string) (credential.Source, humane.Error) {
	if reference == PlatformSignIn {
		// The scope is the one the Valkey client's module for Google
		// Cloud asks for by default:
		// https://github.com/valkey-io/valkey-go/blob/main/valkeygcp/README.md
		return resolver.account.AccessToken(google.ScopeCloudPlatform), nil
	}

	return resolver.Source(reference)
}

func (resolver *Resolver) secret(rest string) (credential.Source, humane.Error) {
	parts := strings.Split(rest, "/")
	if len(parts) < 2 || len(parts) > 3 || parts[0] == "" || parts[1] == "" || strings.ContainsAny(rest, "?#:%") {
		return nil, malformed("gcp-sm", "gcp-sm://project/name or gcp-sm://project/name/version")
	}

	return resolver.secrets.Secret(parts[0], parts[1], strings.Join(parts[2:], "")), nil
}

func (resolver *Resolver) anthropic(rest string) (credential.Source, humane.Error) {
	ids, query, readable := split(rest)
	if !readable || len(ids) != 2 || ids[0] == "" || ids[1] == "" {
		return nil, malformed("anthropic-wif", "anthropic-wif://organization/fdrl_...?serviceAccount=svac_...&workspace=wrkspc_...")
	}

	federation := anthropic.Federation{Organization: ids[0], Rule: ids[1], ServiceAccount: query.Get("serviceAccount"), Workspace: query.Get("workspace")}

	identity := query.Get("identity")
	if identity == "" {
		identity = IdentityGoogle
	}

	return resolver.Anthropic(federation, identity)
}

// KnownIdentity reports whether Anthropic can read the identity: `google`,
// `kubernetes`, `spiffe` or `file:///path`.
func KnownIdentity(identity string) bool {
	path, isFile := strings.CutPrefix(identity, identityFile)

	return identity == IdentityGoogle || identity == IdentityKubernetes || identity == IdentitySPIFFE || (isFile && strings.HasPrefix(path, "/"))
}

// Anthropic returns the tokens Anthropic hands out for an identity token of
// the platform. The same login is the same source every time, because a
// token file can be traded only once and two sources would race for it.
func (resolver *Resolver) Anthropic(federation anthropic.Federation, identity string) (credential.Source, humane.Error) {
	var prove anthropic.Identity

	switch {
	case identity == IdentityGoogle:
		prove = resolver.account.FreshIdentityToken
	case identity == IdentityKubernetes:
		prove = resolver.cluster.IdentityToken
	case identity == IdentitySPIFFE:
		prove = resolver.workload.IdentityToken
	case KnownIdentity(identity):
		file := static.New(identity, resolver.lookup)
		prove = func(ctx context.Context, _ string) (string, humane.Error) { return file.Token(ctx) }
	default:
		return nil, humane.New("The identity for Anthropic is not one the gateway knows.",
			"Set `workloadIdentity.identity` to `google`, `kubernetes`, `spiffe` or a token file such as `file:///var/run/secrets/anthropic.com/token`.")
	}

	resolver.mutex.Lock()
	defer resolver.mutex.Unlock()

	key := federatedKey{federation: federation, identity: identity}
	if found, exists := resolver.federated[key]; exists {
		return found, nil
	}

	source := anthropic.New(federation, prove, resolver.anthropicOptions...)
	resolver.federated[key] = source

	return source, nil
}

func (resolver *Resolver) azure(rest string) (credential.Source, humane.Error) {
	ids, query, readable := split(rest)

	scope := query.Get("scope")
	if !readable || scope == "" || len(ids) > 2 {
		return nil, malformed("azure", "azure://tenant/client?scope=https://ai.azure.com/.default")
	}

	if len(ids) == 2 && ids[1] != "" {
		return azure.NewFederated(ids[0], ids[1], resolver.account.IdentityToken(azure.Audience), resolver.azureOptions...).Token(scope), nil
	}

	return azure.NewLocal(ids[0], resolver.azureOptions...).Token(scope), nil
}

// split separates the path from the query.
func split(rest string) ([]string, url.Values, bool) {
	path, rawQuery, _ := strings.Cut(rest, "?")
	query, queryErr := url.ParseQuery(rawQuery)

	return strings.Split(path, "/"), query, queryErr == nil
}

// unknownScheme doesn't repeat the reference, which could be a secret pasted
// by mistake.
func unknownScheme() humane.Error {
	return humane.New("A secret reference has no known scheme.",
		"Write it as `env://NAME`, `file:///path` or `gcp-sm://project/name`. Never put the secret itself into the configuration.")
}

func malformed(scheme, form string) humane.Error {
	return humane.New(fmt.Sprintf("A %q reference is incomplete.", scheme), fmt.Sprintf("Write it as `%s`.", form))
}
