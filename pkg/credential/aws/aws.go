// Package aws logs in to AWS and signs requests.
//
//	aws.go    where the keys come from
//	login.go  signs requests with them
//
// The gateway signs its own requests instead of using the Bedrock client,
// because it sends the client's bytes unchanged.
package aws

import (
	"context"
	"fmt"
	"time"

	sdk "github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/credential"
	"github.com/spechtlabs/ai-gateway/pkg/credential/refresh"
)

const (
	// Audience is what the identity token for AWS is issued for. The role's
	// trust policy has to name the same value.
	Audience = "sts.amazonaws.com"

	// sessionName appears in CloudTrail.
	sessionName = "aigw"

	// staticLife is how long keys without an end are kept before the chain
	// is asked again.
	staticLife = 15 * time.Minute
)

// Keys are the credentials of one identity on AWS.
type Keys struct {
	cache *refresh.Cache
	key   refresh.Key
	clock func() time.Time
}

type settings struct {
	clock    func() time.Time
	endpoint string
	provider sdk.CredentialsProvider
}

// Option configures Keys.
type Option func(*settings)

// WithClock injects the clock.
func WithClock(clock func() time.Time) Option {
	return func(settings *settings) { settings.clock = clock }
}

// WithSTSURL replaces the regional address of AWS STS.
func WithSTSURL(address string) Option {
	return func(settings *settings) { settings.endpoint = address }
}

// WithProvider replaces the SDK's default chain in NewLocal.
func WithProvider(provider sdk.CredentialsProvider) Option {
	return func(settings *settings) { settings.provider = provider }
}

func newSettings(options []Option) *settings {
	settings := &settings{clock: time.Now}
	for _, option := range options {
		option(settings)
	}

	return settings
}

// NewLocal uses the developer's own login, for example from `aws sso login`.
// The profile can be empty.
func NewLocal(region, profile string, options ...Option) *Keys {
	settings := newSettings(options)

	fetch := func(ctx context.Context, key refresh.Key) (refresh.Token, humane.Error) {
		const advice = "Run `aws sso login`, or set `role` for the upstream."

		provider := settings.provider
		if provider == nil {
			loaded, loadErr := config.LoadDefaultConfig(ctx, config.WithRegion(region), config.WithSharedConfigProfile(key.Identity))
			if loadErr != nil {
				return refresh.Token{}, humane.Wrap(loadErr, "The local AWS configuration can't be read.", advice)
			}

			provider = loaded.Credentials
		}

		keys, keysErr := provider.Retrieve(ctx)
		if keysErr != nil {
			return refresh.Token{}, humane.Wrap(keysErr, "There is no local login for AWS.", advice)
		}

		token := refresh.Token{Value: keys.SecretAccessKey, KeyID: keys.AccessKeyID, Session: keys.SessionToken, Expires: settings.clock().Add(staticLife)}
		if keys.CanExpire {
			token.Expires = keys.Expires
		}

		return token, nil
	}

	return &Keys{cache: refresh.New(fetch, refresh.WithClock(settings.clock)), key: refresh.Key{Identity: profile}, clock: settings.clock}
}

// NewRole takes on the role with an identity token, so that no key is stored.
// https://docs.aws.amazon.com/STS/latest/APIReference/API_AssumeRoleWithWebIdentity.html
func NewRole(region, role string, identity credential.Source, options ...Option) *Keys {
	settings := newSettings(options)

	client := sts.New(sts.Options{Region: region, Credentials: sdk.AnonymousCredentials{}}, func(stsOptions *sts.Options) {
		if settings.endpoint != "" {
			stsOptions.BaseEndpoint = sdk.String(settings.endpoint)
		}
	})

	fetch := func(ctx context.Context, key refresh.Key) (refresh.Token, humane.Error) {
		token, tokenErr := identity.Token(ctx)
		if tokenErr != nil {
			return refresh.Token{}, humane.Wrap(tokenErr, "There is no identity token for AWS.", "Run the gateway with a Google service account, or remove `role` to use a local login.")
		}

		answer, assumeErr := client.AssumeRoleWithWebIdentity(ctx, &sts.AssumeRoleWithWebIdentityInput{
			RoleArn: sdk.String(key.Identity), RoleSessionName: sdk.String(sessionName), WebIdentityToken: sdk.String(token),
		})
		if assumeErr != nil {
			return refresh.Token{}, humane.Wrap(assumeErr, fmt.Sprintf("AWS refused the role %q.", key.Identity),
				"Check that the role's trust policy accepts the gateway's service account and the audience `"+Audience+"`.")
		}

		keys := answer.Credentials
		if keys == nil {
			return refresh.Token{}, humane.New("AWS returned no keys for the role.", "Try again.")
		}

		return refresh.Token{
			Value: sdk.ToString(keys.SecretAccessKey), KeyID: sdk.ToString(keys.AccessKeyId),
			Session: sdk.ToString(keys.SessionToken), Expires: sdk.ToTime(keys.Expiration),
		}, nil
	}

	return &Keys{
		cache: refresh.New(fetch, refresh.WithClock(settings.clock)),
		key:   refresh.Key{Identity: role, Audience: Audience, Scope: region}, clock: settings.clock,
	}
}
