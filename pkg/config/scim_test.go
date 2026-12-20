package config_test

import (
	"strings"
	"testing"
	"time"

	"github.com/spechtlabs/ai-gateway/pkg/config"
)

func TestProvisioningSettings(t *testing.T) {
	t.Parallel()

	entra := config.Issuer{Name: "entra", Issuer: "https://login.microsoftonline.com/tenant/v2.0", Audiences: []string{"client-id"}, UserClaim: "oid"}
	federation := config.Federation{
		Issuer: "https://login.microsoftonline.com/tenant/v2.0", Audience: "api://workload", AuthorizedParty: "provisioning-client", ClientID: "aigw-scim",
	}

	cases := []struct {
		name  string
		users config.Users
		scim  config.SCIM
		// want is a part of the problem. Empty means that these settings
		// are no problem.
		want string
	}{
		{name: "nothing set"},
		{name: "sign-in creates users", users: config.Users{Create: "signIn"}},
		{name: "a static token", scim: config.SCIM{Issuer: "entra", Tokens: []string{"gcp-sm://project/scim-token"}}},
		{name: "two static tokens and strict members", scim: config.SCIM{Issuer: "entra", Members: "strict", Tokens: []string{"env://OLD", "env://NEW"}}},
		{name: "federation", users: config.Users{Create: "provisioned", ServiceAccounts: []string{"entra:app"}}, scim: config.SCIM{Issuer: "entra", Federation: federation}},
		{name: "the token of the identity provider itself", scim: config.SCIM{Issuer: "entra", Issuers: []config.Issuer{
			{Name: "provisioning", Issuer: "https://sts.windows.net/tenant/", Audiences: []string{"8adf8e6e-67b2-4cf2-a259-e3dc5476c621"}},
		}}},

		{name: "an unknown way to create users", users: config.Users{Create: "scim"}, want: "Set `auth.users.create` to one of"},
		{name: "only provisioned users, and no SCIM", users: config.Users{Create: "provisioned"}, want: "Set up `scim`, or nobody can sign in"},
		{name: "tokens without an issuer", scim: config.SCIM{Tokens: []string{"env://TOKEN"}}, want: "Set `scim.issuer` to the name of the issuer"},
		{name: "an issuer nobody signs in with", scim: config.SCIM{Issuer: "okta", Tokens: []string{"env://TOKEN"}}, want: "which is no name in `auth.issuers`"},
		{name: "no way to call", scim: config.SCIM{Issuer: "entra"}, want: "Set one of `scim.federation`, `scim.tokens` and `scim.issuers`"},
		{name: "three tokens", scim: config.SCIM{Issuer: "entra", Tokens: []string{"env://A", "env://B", "env://C"}}, want: "or two while you replace one"},
		{name: "an empty token", scim: config.SCIM{Issuer: "entra", Tokens: []string{""}}, want: "An empty one is not allowed"},
		{name: "unknown strictness", scim: config.SCIM{Issuer: "entra", Members: "loose", Tokens: []string{"env://A"}}, want: "Set `scim.members` to one of"},
		{name: "a SCIM issuer without an audience", scim: config.SCIM{Issuer: "entra", Issuers: []config.Issuer{{Name: "provisioning", Issuer: "https://sts.windows.net/tenant/"}}},
			want: "Otherwise any token of that issuer could change your users"},
		{name: "a SCIM issuer without a name", scim: config.SCIM{Issuer: "entra", Issuers: []config.Issuer{{Issuer: "https://sts.windows.net/tenant/", Audiences: []string{"a"}}}},
			want: "Give every issuer in `scim.issuers` a `name` of its own"},
		{name: "a SCIM issuer over plain http", scim: config.SCIM{Issuer: "entra", Issuers: []config.Issuer{{Name: "p", Issuer: "http://sts.example.com/", Audiences: []string{"a"}}}},
			want: "Use an https address for SCIM issuer"},
		{name: "federation that trusts every application", scim: config.SCIM{Issuer: "entra", Federation: config.Federation{Issuer: federation.Issuer, Audience: "api://workload"}},
			want: "any application of the tenant could get a token"},
		{name: "federation keys without its issuer", scim: config.SCIM{Issuer: "entra", Tokens: []string{"env://A"}, Federation: config.Federation{Audience: "api://workload"}},
			want: "Set `scim.federation.issuer`"},
		{name: "tokens that live too long", scim: config.SCIM{Issuer: "entra", Federation: func() config.Federation {
			long := federation
			long.TokenLifetime = 24 * time.Hour

			return long
		}()}, want: "between 1h and 6h"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			settings := &config.Config{Auth: config.Auth{Issuers: []config.Issuer{entra}, Users: tc.users}, SCIM: tc.scim}

			problems := ""
			if validateErr := settings.Validate(); validateErr != nil {
				problems = validateErr.Display()
			}

			// Other parts of this small configuration are incomplete too.
			mentions := strings.Contains(problems, "scim") || strings.Contains(problems, "SCIM") || strings.Contains(problems, "auth.users")
			if mentions != (tc.want != "") || !strings.Contains(problems, tc.want) {
				t.Errorf("problems = %s\nwant %q", problems, tc.want)
			}
		})
	}
}
