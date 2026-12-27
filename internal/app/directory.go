package app

import (
	"context"
	"net/http"
	"sync/atomic"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/adminapi"
	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/guard/policy"
	"github.com/spechtlabs/ai-gateway/pkg/guard/policy/survey"
	"github.com/spechtlabs/ai-gateway/pkg/identity"
	"github.com/spechtlabs/ai-gateway/pkg/identity/directory"
	"github.com/spechtlabs/ai-gateway/pkg/identity/jwt"
	"github.com/spechtlabs/ai-gateway/pkg/identity/scim"
	"github.com/spechtlabs/ai-gateway/pkg/metering/budget"
	"github.com/spechtlabs/ai-gateway/pkg/state"
	"github.com/spechtlabs/ai-gateway/pkg/state/snapshot"
	"github.com/spechtlabs/ai-gateway/pkg/store"
	"github.com/spechtlabs/ai-gateway/pkg/worker"
)

// provisioned is what a role knows of the users and groups that arrive by
// SCIM. Without SCIM it is empty and changes nothing.
type provisioned struct {
	// book is the directory of this replica, or nil without SCIM.
	book *directory.Book

	// tokens accepts a token without asking the directory.
	tokens identity.Verifier

	// apply adds to a caller what the directory knows, or refuses them.
	apply func(principal identity.Principal) (identity.Principal, humane.Error)
}

// watch keeps the directory of this replica current. Without one a replica
// would let in people the identity provider disabled, so it isn't ready
// before it has loaded one.
func (known provisioned) watch(watcher *snapshot.Watcher) {
	if known.book != nil {
		watcher.Require(state.DocumentDirectory, known.book.Load)
	}
}

// show adds to what the admin API shows of the configuration the single
// users and the groups it names, and what the rules of the policies give a
// group. The limits file is
// asked every time, because it changes. Only with SCIM the API also says
// which groups nobody has.
func (known provisioned) show(view *adminapi.ConfigView, settings *config.Config, limited *atomic.Pointer[budget.Limits], engine *policy.Engine) {
	view.People = func() map[string]string {
		if limits := limited.Load(); limits != nil {
			return adminapi.NamedUsers(limits.Users())
		}

		return adminapi.NamedUsers(nil)
	}

	view.Groups = adminapi.NamedGroups(settings)
	view.Tested = func() []string { return engine.Current().Groups() }
	view.Rules = func(ctx context.Context, group string) []string {
		return survey.New(settings, engine.Current(), nil).Gives(ctx, group)
	}

	if known.book != nil {
		view.KnownGroup, view.OnlyNamed = known.book.Known, known.book.OnlyNamed
	}
}

// listsProvisioned makes the lists of the admin API show a person the
// identity provider sent and who sent a request as one user. Without SCIM
// it changes nothing.
func listsProvisioned(settings *config.Config, database adminapi.Linker) adminapi.Option {
	if !settings.SCIM.Enabled() {
		return func(*adminapi.Handler) {}
	}

	return adminapi.WithProvisioning(database, settings.SCIM.Issuer)
}

// newProvisioned returns the verifier a role uses, with the directory
// applied when SCIM is on.
func newProvisioned(settings *config.Config, tokens identity.Verifier) (identity.Verifier, provisioned) {
	if !settings.SCIM.Enabled() {
		return tokens, provisioned{tokens: tokens, apply: func(principal identity.Principal) (identity.Principal, humane.Error) { return principal, nil }}
	}

	book := directory.NewBook()
	verifier := directory.NewVerifier(tokens, book, directory.Settings{
		Issuer: settings.SCIM.Issuer, Create: directory.Create(settings.Auth.Users.Create), ServiceAccounts: settings.Auth.Users.ServiceAccounts,
	})

	return verifier, provisioned{book: book, tokens: tokens, apply: verifier.Apply}
}

// directoryDocument is what the worker publishes again after Redis lost its
// data. Between that, the `admin` role publishes every change itself.
func directoryDocument(settings *config.Config, source directory.Source) worker.Document {
	return worker.Document{
		Name: state.DocumentDirectory,
		Read: func(ctx context.Context) ([]byte, humane.Error) {
			return directory.Read(ctx, source, settings.SCIM.Issuer)
		},
		Check: func(content []byte) humane.Error {
			_, parseErr := directory.Parse(content)

			return parseErr
		},
	}
}

// scimIssuers are the issuers whose signed tokens the SCIM server takes. A
// provisioning client has no user, so its issuer names it.
func scimIssuers(settings *config.Config) []config.Issuer {
	issuers := make([]config.Issuer, 0, len(settings.SCIM.Issuers))

	for _, issuer := range settings.SCIM.Issuers {
		if issuer.UserClaim == "" {
			issuer.UserClaim = "iss"
		}

		issuers = append(issuers, issuer)
	}

	return issuers
}

// directoryStore is what the SCIM server needs of Postgres.
type directoryStore interface {
	store.Directory
	directory.Source
}

// scimState is what the SCIM server needs of Redis: a place for the tokens
// it hands out, and the shelf of published documents.
type scimState interface {
	scim.Values
	directory.Shelf
}

// newSCIM returns what adds the SCIM server of the `admin` role to a mux,
// and starts what keeps the replicas informed of its changes until ctx
// ends. Without `scim` it adds nothing.
func (connections *connections) newSCIM(ctx context.Context, settings *config.Config, database directoryStore, shared scimState, signals *signals) (func(mux *http.ServeMux), humane.Error) {
	if !settings.SCIM.Enabled() {
		return func(*http.ServeMux) {}, nil
	}

	access, accessErr := connections.scimAccess(settings, shared)
	if accessErr != nil {
		return nil, accessErr
	}

	publisher := directory.NewPublisher(database, shared, settings.SCIM.Issuer, signals.Logger)
	server := scim.New(database, access, scim.WithLogger(signals.Logger), scim.WithChanged(publisher.Changed),
		scim.WithStrictMembers(settings.SCIM.Members == "strict"), scim.WithSource(scim.Forwarded(settings.SCIM.TrustedProxies)))

	go publisher.Follow(ctx)

	return func(mux *http.ServeMux) { mux.Handle(scim.Path, server) }, nil
}

// scimAccess is who may call the SCIM server.
func (connections *connections) scimAccess(settings *config.Config, issued scim.Values) (*scim.Access, humane.Error) {
	var access []scim.AccessOption

	secrets := make([]scim.Secret, 0, len(settings.SCIM.Tokens))

	for _, reference := range settings.SCIM.Tokens {
		secret, secretErr := connections.password(reference, "scim.tokens")
		if secretErr != nil {
			return nil, secretErr
		}

		secrets = append(secrets, secret)
	}

	if len(secrets) > 0 {
		access = append(access, scim.WithSecrets(secrets...))
	}

	if issuers := scimIssuers(settings); len(issuers) > 0 {
		access = append(access, scim.WithTokens(jwt.New(issuers)))
	}

	if federation := settings.SCIM.Federation; federation.Issuer != "" {
		access = append(access, scim.WithFederation(scim.Federation{
			Assertions: jwt.New([]config.Issuer{{
				Name: "federation", Issuer: federation.Issuer, JWKSURL: federation.JWKSURL, Audiences: []string{federation.Audience},
				UserClaim: "sub", Match: map[string]string{"azp": federation.AuthorizedParty},
			}}),
			ClientID: federation.ClientID, Lifetime: federation.TokenLifetime, Issued: issued,
		}))
	}

	return scim.NewAccess(access...), nil
}
