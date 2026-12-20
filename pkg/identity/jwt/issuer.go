package jwt

import (
	"context"
	"errors"
	"net/http"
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
	return []string{oidc.RS256, oidc.RS384, oidc.RS512, oidc.ES256, oidc.ES384, oidc.ES512, oidc.PS256, oidc.PS384, oidc.PS512, oidc.EdDSA}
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

	// The key set outlives this request, so it must not stop with it.
	keyCtx := oidc.ClientContext(context.WithoutCancel(ctx), issuer.client)

	// The audience is checked in principal, because there can be several.
	settings := &oidc.Config{SkipClientIDCheck: true, Now: issuer.clock}

	if issuer.settings.JWKSURL != "" {
		// Without the issuer's own list, the library takes RS256 alone,
		// and an issuer that signs with another kind of key would be
		// refused. None of these is a shared secret.
		settings.SupportedSigningAlgs = signingAlgorithms()
		issuer.ready = oidc.NewVerifier(issuer.settings.Issuer, oidc.NewRemoteKeySet(keyCtx, issuer.settings.JWKSURL), settings)

		return issuer.ready, nil
	}

	provider, discoverErr := oidc.NewProvider(keyCtx, issuer.settings.Issuer)
	if discoverErr != nil {
		issuer.failedAt = issuer.clock()
		issuer.failure = unreachable(discoverErr)

		return nil, issuer.failure
	}

	issuer.ready = provider.Verifier(settings)

	return issuer.ready, nil
}
