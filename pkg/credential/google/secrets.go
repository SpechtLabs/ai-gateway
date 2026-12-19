package google

import (
	"context"
	"fmt"
	"hash/crc32"
	"strconv"
	"strings"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/credential"
	"github.com/spechtlabs/ai-gateway/pkg/credential/refresh"
	"github.com/spechtlabs/ai-gateway/pkg/credential/rest"
)

const (
	// secretManagerURL is documented at
	// https://cloud.google.com/secret-manager/docs/reference/rest/v1/projects.secrets.versions/access
	secretManagerURL = "https://secretmanager.googleapis.com" //nolint:gosec // An address, not a secret.

	// secretLife is how long a secret is used when Secret Manager is down.
	secretLife = time.Hour

	// secretAge is how old a secret gets before it is read again, so that a
	// rotated one arrives within minutes.
	secretAge = 5 * time.Minute

	// latest is the newest version of a secret.
	latest = "latest"
)

// Secrets reads Secret Manager.
type Secrets struct {
	login credential.Login
	url   string
	rest  *rest.Client
	clock func() time.Time
	cache *refresh.Cache
}

// SecretsOption configures Secrets.
type SecretsOption func(*Secrets)

// WithSecretManagerURL replaces the public address.
func WithSecretManagerURL(address string) SecretsOption {
	return func(secrets *Secrets) { secrets.url = strings.TrimSuffix(address, "/") }
}

// WithSecretsClock injects the clock.
func WithSecretsClock(clock func() time.Time) SecretsOption {
	return func(secrets *Secrets) { secrets.clock = clock }
}

// NewSecrets returns a reader that logs in with the access tokens.
func NewSecrets(accessTokens credential.Source, options ...SecretsOption) *Secrets {
	secrets := &Secrets{login: credential.NewBearer(accessTokens), url: secretManagerURL, rest: rest.New(), clock: time.Now}
	for _, option := range options {
		option(secrets)
	}

	secrets.cache = refresh.New(secrets.fetch, refresh.WithClock(secrets.clock), refresh.WithRefreshBefore(secretLife-secretAge))

	return secrets
}

// Secret returns a source for one secret. An empty version means the latest.
func (secrets *Secrets) Secret(project, name, version string) *refresh.Source {
	if version == "" {
		version = latest
	}

	return secrets.cache.Source(refresh.Key{Tenant: project, Audience: name, Scope: version})
}

func (secrets *Secrets) fetch(ctx context.Context, key refresh.Key) (refresh.Token, humane.Error) {
	var answer struct {
		Payload struct {
			Data     []byte `json:"data"`
			Checksum string `json:"dataCrc32c"`
		} `json:"payload"`
	}

	address := fmt.Sprintf("%s/v1/projects/%s/secrets/%s/versions/%s:access", secrets.url, key.Tenant, key.Audience, key.Scope)
	if askErr := secrets.rest.JSON(ctx, rest.Request{URL: address, Login: secrets.login}, &answer); askErr != nil {
		return refresh.Token{}, humane.Wrap(askErr, fmt.Sprintf("The secret %q can't be read.", key.Audience),
			"Check that it exists in the project and that the gateway's service account has the role Secret Manager Secret Accessor.")
	}

	if !intact(answer.Payload.Data, answer.Payload.Checksum) {
		return refresh.Token{}, humane.New(fmt.Sprintf("The secret %q arrived damaged.", key.Audience), "Try again.")
	}

	value := strings.TrimSpace(string(answer.Payload.Data))
	if value == "" {
		return refresh.Token{}, humane.New(fmt.Sprintf("The secret %q is empty.", key.Audience), "Add a version with the secret.")
	}

	return refresh.Token{Value: value, Expires: secrets.clock().Add(secretLife)}, nil
}

// intact compares the checksum Google sends with the data. Google recommends
// this check, and leaves the field out for some old versions.
func intact(data []byte, checksum string) bool {
	if checksum == "" {
		return true
	}

	want, parseErr := strconv.ParseInt(checksum, 10, 64)

	return parseErr == nil && want == int64(crc32.Checksum(data, crc32.MakeTable(crc32.Castagnoli)))
}
