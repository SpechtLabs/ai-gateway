// Package connect builds the clients for the configured upstreams: which
// package serves which type, and how it logs in.
//
//	connect.go  clients and provers
//	logins.go   the logins of each cloud
package connect

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/credential"
	federation "github.com/spechtlabs/ai-gateway/pkg/credential/anthropic"
	"github.com/spechtlabs/ai-gateway/pkg/credential/google"
	signing "github.com/spechtlabs/ai-gateway/pkg/credential/oracle"
	"github.com/spechtlabs/ai-gateway/pkg/credential/resolver"
	"github.com/spechtlabs/ai-gateway/pkg/guard/retention"
	"github.com/spechtlabs/ai-gateway/pkg/provider"
	"github.com/spechtlabs/ai-gateway/pkg/provider/anthropic"
	"github.com/spechtlabs/ai-gateway/pkg/provider/bedrock"
	"github.com/spechtlabs/ai-gateway/pkg/provider/foundry"
	"github.com/spechtlabs/ai-gateway/pkg/provider/mock"
	"github.com/spechtlabs/ai-gateway/pkg/provider/oracle"
	"github.com/spechtlabs/ai-gateway/pkg/provider/transport"
	"github.com/spechtlabs/ai-gateway/pkg/provider/vercel"
)

// Connector builds clients.
type Connector struct {
	references  *resolver.Resolver
	account     *google.Account
	development bool
	firstByte   time.Duration
}

// Option configures a Connector.
type Option func(*Connector)

// WithFirstByteTimeout sets the wait for the first byte of upstreams that
// set none themselves. Zero leaves the default of the transport.
func WithFirstByteTimeout(timeout time.Duration) Option {
	return func(connector *Connector) { connector.firstByte = timeout }
}

// New returns a connector. In development, it uses the developer's own
// logins at AWS and Azure where no role or app is configured.
func New(references *resolver.Resolver, account *google.Account, development bool, options ...Option) *Connector {
	connector := &Connector{references: references, account: account, development: development}
	for _, option := range options {
		option(connector)
	}

	return connector
}

// timeouts are the waits for an upstream. Its own first-byte timeout wins
// over the one of the failover settings.
func (connector *Connector) timeouts(upstream config.Upstream) transport.Settings {
	return transport.Settings{FirstByteTimeout: cmp.Or(upstream.FirstByteTimeout, connector.firstByte), IdleTimeout: upstream.IdleTimeout}
}

// Provider returns the client for an upstream, and the credentials it
// needs. Ask them for a token once at the start, so that a missing secret
// shows up then and not with the first request.
func (connector *Connector) Provider(upstream config.Upstream) (provider.Provider, []credential.Source, humane.Error) {
	settings := connector.timeouts(upstream)

	switch upstream.Type {
	case config.UpstreamMock:
		return connector.mock(upstream), nil, nil
	case config.UpstreamBedrock:
		keys := connector.aws(upstream.Region, upstream.Role)
		client := bedrock.New(upstream.Region, func(service string) credential.Login { return keys.Login(service, upstream.Region) },
			bedrock.WithSettings(settings))

		return client, nil, nil
	case config.UpstreamFoundry:
		return connector.foundry(upstream, settings)
	case config.UpstreamOracle:
		return connector.oracle(upstream, settings)
	case config.UpstreamAnthropic, config.UpstreamVercel:
		return connector.keyed(upstream, settings)
	default:
		return nil, nil, unknown(upstream)
	}
}

// mock calls cmd/aigw-mock, which accepts any key.
func (connector *Connector) mock(upstream config.Upstream) provider.Provider {
	return anyFormat{base: strings.TrimSuffix(upstream.BaseURL, "/"), client: transport.New(connector.timeouts(upstream), "Request-Id", "X-Request-Id")}
}

// keyed builds clients that log in with one secret or one exchanged token.
func (connector *Connector) keyed(upstream config.Upstream, settings transport.Settings) (provider.Provider, []credential.Source, humane.Error) {
	source, federated, sourceErr := connector.key(upstream)
	if sourceErr != nil {
		return nil, nil, sourceErr
	}

	sources := []credential.Source{source}

	switch upstream.Type { //nolint:exhaustive // The caller picked out the others.
	case config.UpstreamVercel:
		options := []vercel.Option{vercel.WithSettings(settings)}
		if upstream.BaseURL != "" {
			options = append(options, vercel.WithBaseURL(upstream.BaseURL))
		}

		return vercel.New(source, options...), sources, nil
	default:
		options := []anthropic.Option{anthropic.WithFirstByteTimeout(upstream.FirstByteTimeout), anthropic.WithIdleTimeout(upstream.IdleTimeout)}
		if upstream.BaseURL != "" {
			options = append(options, anthropic.WithBaseURL(upstream.BaseURL))
		}

		if federated {
			return anthropic.NewFederated(source, options...), sources, nil
		}

		return anthropic.New(source, options...), sources, nil
	}
}

// oracle signs requests with a user's key, or logs in with a key of the
// Generative AI service.
func (connector *Connector) oracle(upstream config.Upstream, settings transport.Settings) (provider.Provider, []credential.Source, humane.Error) {
	options := []oracle.Option{oracle.WithSettings(settings), oracle.WithBaseURL(upstream.BaseURL), oracle.WithProject(upstream.Project)}

	if !upstream.Signing.Set() {
		source, sourceErr := connector.references.Source(upstream.APIKey)
		if sourceErr != nil {
			return nil, nil, humane.Wrap(sourceErr, "An upstream's `apiKey` can't be used.", "Correct the reference.")
		}

		return oracle.New(upstream.Region, upstream.Compartment, credential.NewBearer(source), options...), []credential.Source{source}, nil
	}

	key, keyErr := connector.references.Source(upstream.Signing.PrivateKey)
	if keyErr != nil {
		return nil, nil, humane.Wrap(keyErr, "An upstream's `signing.privateKey` can't be used.", "Correct the reference.")
	}

	login := signing.New(signing.Identity{Tenancy: upstream.Signing.Tenancy, User: upstream.Signing.User, Fingerprint: upstream.Signing.Fingerprint}, key)

	return oracle.New(upstream.Region, upstream.Compartment, login, options...), []credential.Source{login.Checked()}, nil
}

func (connector *Connector) foundry(upstream config.Upstream, settings transport.Settings) (provider.Provider, []credential.Source, humane.Error) {
	options := []foundry.Option{foundry.WithSettings(settings)}
	if upstream.BaseURL != "" {
		options = append(options, foundry.WithBaseURL(upstream.BaseURL))
	}

	if upstream.APIKey != "" {
		key, keyErr := connector.references.Source(upstream.APIKey)
		if keyErr != nil {
			return nil, nil, humane.Wrap(keyErr, "An upstream's `apiKey` can't be used.", "Correct the reference.")
		}

		return foundry.New(upstream.Resource, func(string) credential.Login { return foundry.KeyLogin(key) }, options...), []credential.Source{key}, nil
	}

	app := connector.azure(upstream)

	return foundry.New(upstream.Resource, func(scope string) credential.Login { return credential.NewBearer(app.Token(scope)) }, options...),
		[]credential.Source{app.Token(foundry.ScopeOpenAI)}, nil
}

// Prover returns what asks the upstream about its retention, or nil if
// nothing can be asked. Such an upstream never counts as keeping nothing.
func (connector *Connector) Prover(upstream config.Upstream) (retention.Prover, humane.Error) {
	switch upstream.Type {
	case config.UpstreamMock:
		return mock.NewProver(upstream.BaseURL), nil
	case config.UpstreamVercel:
		return vercel.NewProver(), nil
	case config.UpstreamBedrock:
		keys := connector.aws(upstream.Region, upstream.Role)

		var options []bedrock.Option
		if slices.ContainsFunc(upstream.Models, func(entry config.UpstreamModel) bool { return strings.HasPrefix(entry.Model, "gpt-") }) {
			options = append(options, bedrock.WithOpenAI())
		}

		return bedrock.NewProver(upstream.Region, func(service string) credential.Login { return keys.Login(service, upstream.Region) }, options...), nil
	case config.UpstreamFoundry:
		if upstream.Subscription == "" || upstream.ResourceGroup == "" || upstream.APIKey != "" {
			return nil, nil
		}

		account := foundry.Account{Subscription: upstream.Subscription, ResourceGroup: upstream.ResourceGroup, Resource: upstream.Resource}

		return foundry.NewProver(account, credential.NewBearer(connector.azure(upstream).Token(scopeManagement))), nil
	case config.UpstreamAnthropic:
		if upstream.Workspace == "" {
			return nil, nil
		}

		login, loginErr := connector.Anthropic(upstream)
		if loginErr != nil {
			return nil, loginErr
		}

		return anthropic.NewProver(upstream.BaseURL, upstream.Workspace, login), nil
	case config.UpstreamOracle:
		return nil, nil
	default:
		return nil, unknown(upstream)
	}
}

// Anthropic returns the login for Anthropic's API.
func (connector *Connector) Anthropic(upstream config.Upstream) (credential.Login, humane.Error) {
	source, federated, sourceErr := connector.key(upstream)
	if sourceErr != nil {
		return nil, sourceErr
	}

	if federated {
		return credential.NewBearer(source), nil
	}

	return credential.NewHeader(source, "X-Api-Key"), nil
}

// key returns the secret of an upstream that logs in with one, and whether
// it is a token Anthropic handed out for the platform's identity, which
// goes into another header than a key.
func (connector *Connector) key(upstream config.Upstream) (credential.Source, bool, humane.Error) {
	if identity := upstream.WorkloadIdentity; identity.Set() && upstream.Type == config.UpstreamAnthropic {
		source, sourceErr := connector.references.Anthropic(federation.Federation{
			Organization: identity.Organization, Rule: identity.Rule, ServiceAccount: identity.ServiceAccount, Workspace: upstream.Workspace,
		}, identity.Identity)
		if sourceErr != nil {
			return nil, false, humane.Wrap(sourceErr, "An upstream's `workloadIdentity` can't be used.", "Correct `workloadIdentity.identity`.")
		}

		return source, true, nil
	}

	source, sourceErr := connector.references.Source(upstream.APIKey)
	if sourceErr != nil {
		return nil, false, humane.Wrap(sourceErr, "An upstream's `apiKey` can't be used.", "Correct the reference.")
	}

	return source, strings.HasPrefix(upstream.APIKey, "anthropic-wif://"), nil
}

func unknown(upstream config.Upstream) humane.Error {
	return humane.New(fmt.Sprintf("There is no upstream of the type %q.", upstream.Type), "Correct `type`.")
}
