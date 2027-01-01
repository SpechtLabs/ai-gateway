package app

import (
	"cmp"
	"context"
	"encoding/base64"
	"fmt"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/zap"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/config/remote"
	"github.com/spechtlabs/ai-gateway/pkg/credential"
	"github.com/spechtlabs/ai-gateway/pkg/credential/google"
	"github.com/spechtlabs/ai-gateway/pkg/credential/resolver"
	"github.com/spechtlabs/ai-gateway/pkg/envelope/keyring"
	"github.com/spechtlabs/ai-gateway/pkg/guard/retention"
	"github.com/spechtlabs/ai-gateway/pkg/provider"
	"github.com/spechtlabs/ai-gateway/pkg/provider/connect"
	"github.com/spechtlabs/ai-gateway/pkg/provider/providerotel"
	"github.com/spechtlabs/ai-gateway/pkg/state/redis"
)

func newAccount() *google.Account { return google.New() }

func newReader(account *google.Account) *remote.Reader {
	return remote.New(credential.NewBearer(account.AccessToken(google.ScopeCloudPlatform)))
}

// connections are the logins of a process.
type connections struct {
	account   *google.Account
	secrets   *resolver.Resolver
	connector *connect.Connector
	files     *remote.Reader

	// version is the release of this program.
	version string

	// pooled are the stores of a process that runs several roles.
	pooled pooled

	// own is set in a process that runs the worker's jobs next to the
	// gateway: it then decides with its own files alone.
	own *own
}

func (app *App) newConnections(settings *config.Config) *connections {
	account := newAccount()
	secrets := resolver.New(app.lookup, account)

	return &connections{account: account, secrets: secrets, connector: connect.New(secrets, account, settings.Development, connect.WithFirstByteTimeout(settings.Failover.Timeout)), files: newReader(account), version: app.build.Version}
}

// password returns a secret that is read for every new connection. An empty
// reference means that there is none.
func (connections *connections) password(reference, setting string) (func(ctx context.Context) (string, humane.Error), humane.Error) {
	if reference == "" {
		return nil, nil
	}

	source, sourceErr := connections.secrets.Source(reference)
	if sourceErr != nil {
		return nil, humane.Wrap(sourceErr, fmt.Sprintf("`%s` can't be used.", setting), "Correct the reference.")
	}

	return source.Token, nil
}

func (connections *connections) newRedis(settings config.Redis) (*redis.Store, humane.Error) {
	password, passwordErr := connections.redisPassword(settings.Password)
	if passwordErr != nil {
		return nil, passwordErr
	}

	authorities, authoritiesErr := connections.password(settings.CA, "state.redis.ca")
	if authoritiesErr != nil {
		return nil, authoritiesErr
	}

	connection := redis.Settings{
		Address: settings.Address, Username: settings.Username, Password: password,
		TLS: settings.TLS, CA: authorities, ServerName: settings.ServerName,
	}

	// A token of the platform is the password of one user, and it expires.
	if settings.Password == resolver.PlatformSignIn {
		connection.Username, connection.MaxAge = cmp.Or(settings.Username, redis.TokenUser), redis.TokenMaxAge
	}

	return redis.New(connection), nil
}

// redisPassword is password for `state.redis.password`, where the identity
// of the platform needs a token of its own kind.
func (connections *connections) redisPassword(reference string) (func(ctx context.Context) (string, humane.Error), humane.Error) {
	if reference == "" {
		return nil, nil
	}

	source, sourceErr := connections.secrets.Memorystore(reference)
	if sourceErr != nil {
		return nil, humane.Wrap(sourceErr, "`state.redis.password` can't be used.", "Correct the reference.")
	}

	return source.Token, nil
}

// newProviders returns a guarded client for every upstream, and why some
// can't be used. In development, upstreams without a credential are off.
// Elsewhere they stay on: a provider that can't issue a token right now must
// not keep a replica from starting, and its requests move on.
func (connections *connections) newProviders(ctx context.Context, settings *config.Config, gate *retention.Gate, signals *signals) (map[string]provider.Provider, map[string]string, humane.Error) {
	providers, unavailable := map[string]provider.Provider{}, map[string]string{}

	for name, upstream := range settings.Upstreams {
		client, sources, connectErr := connections.connector.Provider(upstream)
		if connectErr != nil {
			return nil, nil, humane.Wrap(connectErr, fmt.Sprintf("The upstream %q can't be used.", name), "Correct its entry in `upstreams`.")
		}

		if tokenErr := checkSources(ctx, sources); tokenErr != nil {
			signals.Logger.Ctx(ctx).Error("upstream has no credential", zap.String("upstream", name), zap.Bool("off", settings.Development), zap.Error(tokenErr))

			if settings.Development {
				unavailable[name] = "it has no credential"
			}
		}

		providers[name] = guarded(name, client, gate, signals.Tracer)
	}

	return providers, unavailable, nil
}

// checkSources returns the problem of the first source without a token.
func checkSources(ctx context.Context, sources []credential.Source) humane.Error {
	for _, source := range sources {
		if _, tokenErr := source.Token(ctx); tokenErr != nil {
			return humane.Wrap(tokenErr, "A credential can't be used.", "Check the reference and what it points to.")
		}
	}

	return nil
}

func guarded(name string, client provider.Provider, gate *retention.Gate, tracer trace.Tracer) provider.Provider {
	return provider.NewGuarded(name, providerotel.New(name, client, tracer), gate)
}

// newProvers returns what asks the upstreams about their retention. Those
// that can't be asked never qualify for a rule.
func (connections *connections) newProvers(settings *config.Config) (map[string]retention.Prover, humane.Error) {
	provers := map[string]retention.Prover{}

	for name, upstream := range settings.Upstreams {
		prover, proverErr := connections.connector.Prover(upstream)
		if proverErr != nil {
			return nil, humane.Wrap(proverErr, fmt.Sprintf("The upstream %q can't be asked about its retention.", name), "Correct its entry in `upstreams`.")
		}

		if prover != nil {
			provers[name] = prover
		}
	}

	return provers, nil
}

// newKeys returns the keys of a key set, or nothing if none are configured.
// `where` is the setting they come from, for the messages.
func (connections *connections) newKeys(ctx context.Context, settings config.Sealing, where string) ([]keyring.Key, humane.Error) {
	keys := make([]keyring.Key, 0, len(settings.Keys))

	for _, configured := range settings.Keys {
		wrap := func(cause humane.Error) humane.Error {
			return humane.Wrap(cause, fmt.Sprintf("The key %q can't be used.", configured.ID), "Check its entry in `"+where+"`.")
		}

		source, sourceErr := connections.secrets.Source(configured.Secret)
		if sourceErr != nil {
			return nil, wrap(sourceErr)
		}

		encoded, tokenErr := source.Token(ctx)
		if tokenErr != nil {
			return nil, wrap(tokenErr)
		}

		secret, decodeErr := base64.StdEncoding.DecodeString(encoded)
		if decodeErr != nil {
			return nil, wrap(humane.New("The secret is not base64.", "Create one with `openssl rand -base64 32`."))
		}

		if configured.KMSKey != "" {
			opened, kmsErr := google.NewKMS(connections.account.AccessToken(google.ScopeCloudPlatform), configured.KMSKey).Decrypt(ctx, secret, []byte(configured.ID))
			if kmsErr != nil {
				return nil, wrap(kmsErr)
			}

			secret = opened
		}

		if len(secret) != keyring.KeySize {
			return nil, wrap(humane.New(fmt.Sprintf("The secret has %d bytes instead of %d.", len(secret), keyring.KeySize), "Create one with `openssl rand -base64 32`."))
		}

		keys = append(keys, keyring.Key{ID: configured.ID, Secret: secret})
	}

	return keys, nil
}
