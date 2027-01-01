package jwt

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/identity"
)

const (
	// keyTimeout bounds every request to an issuer.
	keyTimeout = 5 * time.Second

	// retryDelay is the pause after an issuer didn't answer, so that a
	// broken one doesn't hold up every request.
	retryDelay = 5 * time.Second
)

// issuer is one configured issuer and its signing keys.
type issuer struct {
	settings config.Issuer
	clock    Clock
	client   *http.Client

	mutex    sync.Mutex
	ready    *oidc.IDTokenVerifier
	failure  humane.Error
	failedAt time.Time
}

func newIssuer(settings config.Issuer, clock Clock) *issuer {
	return &issuer{settings: settings, clock: clock, client: &http.Client{Timeout: keyTimeout}}
}

// signingAlgorithms are the signatures a public key can check.
func signingAlgorithms() []string {
	algorithms := make([]string, 0, len(config.SignatureAlgorithms()))
	for _, algorithm := range config.SignatureAlgorithms() {
		algorithms = append(algorithms, string(algorithm))
	}

	return algorithms
}

// unreachable describes an issuer that doesn't hand out its keys.
func unreachable(cause error) humane.Error {
	return humane.Wrap(errors.Join(identity.ErrIssuerUnreachable, cause), "The sign-in service that issued your token can't be reached.",
		"Try again in a few seconds.", "Tell an administrator if it stays like this.")
}

// checker returns the verifier, and asks the issuer for its keys' address
// the first time.
func (issuer *issuer) checker(ctx context.Context) (*oidc.IDTokenVerifier, humane.Error) {
	issuer.mutex.Lock()
	defer issuer.mutex.Unlock()

	if issuer.ready != nil {
		return issuer.ready, nil
	}

	if issuer.failure != nil && issuer.clock().Sub(issuer.failedAt) < retryDelay {
		return nil, issuer.failure
	}

	// The audience is checked in principal, because there can be several.
	settings := &oidc.Config{SkipClientIDCheck: true, Now: issuer.clock}

	if issuer.settings.OwnKeys() {
		// The keys are in the configuration. Nobody is asked for anything,
		// so nothing here can fail later.
		keys, keysErr := newOwnKeys(issuer.settings)
		if keysErr != nil {
			issuer.failedAt, issuer.failure = issuer.clock(), keysErr

			return nil, issuer.failure
		}

		settings.SupportedSigningAlgs = signingAlgorithms()
		issuer.ready = oidc.NewVerifier(issuer.settings.Issuer, keys, settings)

		return issuer.ready, nil
	}

	if issuer.settings.JWKSURL != "" {
		// Without the issuer's own list, the library takes RS256 alone,
		// and an issuer that signs with another kind of key would be
		// refused. None of these is a shared secret.
		settings.SupportedSigningAlgs = signingAlgorithms()
		issuer.ready = oidc.NewVerifier(issuer.settings.Issuer, newKeySet(issuer.settings.JWKSURL, issuer.client, issuer.clock), settings)

		return issuer.ready, nil
	}

	found, discoverErr := issuer.discover(ctx)
	if discoverErr != nil {
		issuer.failedAt, issuer.failure = issuer.clock(), discoverErr

		return nil, issuer.failure
	}

	// Without a list, the library takes RS256 alone.
	settings.SupportedSigningAlgs = slices.DeleteFunc(found.Algorithms, func(algorithm string) bool { return !slices.Contains(signingAlgorithms(), algorithm) })
	issuer.ready = oidc.NewVerifier(issuer.settings.Issuer, newKeySet(found.Keys, issuer.client, issuer.clock), settings)

	return issuer.ready, nil
}

// description is what is needed of an issuer's own description.
type description struct {
	Keys       string   `json:"jwks_uri"`
	Algorithms []string `json:"id_token_signing_alg_values_supported"`
}

// discover asks an issuer where its keys are. The library checks that the
// description is the one of this issuer.
func (issuer *issuer) discover(ctx context.Context) (description, humane.Error) {
	var found description

	// The answer is for every request that comes after this one, so it
	// must not stop with it.
	provider, discoverErr := oidc.NewProvider(oidc.ClientContext(context.WithoutCancel(ctx), issuer.client), issuer.settings.Issuer)
	if discoverErr != nil {
		return description{}, unreachable(discoverErr)
	}

	if claimsErr := provider.Claims(&found); claimsErr != nil {
		return description{}, unreachable(claimsErr)
	}

	return found, nil
}
