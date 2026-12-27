package access_test

import (
	"context"
	"strings"
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/guard/policy"
	"github.com/spechtlabs/ai-gateway/pkg/guard/policy/policytest"
	"github.com/spechtlabs/ai-gateway/pkg/identity"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/access"
)

const whoMay = `policy test.access: GatewayAccess@1

when user.id != "mock:kim" {
  servers(reason: everyone, groups: ["common"])
}

when "sre" in user.groups {
  servers(reason: they_deploy, groups: ["production"])
}

when user.id == "mock:kim" {
  servers(reason: her_own, groups: ["production"])
}
`

func TestAllows(t *testing.T) {
	t.Parallel()

	grouped := config.MCP{
		Groups:           map[string][]string{"common": {"docs", "git*"}, "production": {"deploy"}},
		RestrictedGroups: []string{"production"},
	}

	cases := []struct {
		name     string
		settings config.MCP
		rules    string
		person   identity.Principal
		server   string
		allowed  bool
	}{
		{name: "no groups: open to all", person: identity.Principal{ID: "mock:eva"}, server: "anything", allowed: true},
		{name: "a group everybody has", settings: grouped, rules: whoMay, person: identity.Principal{ID: "mock:eva"}, server: "github", allowed: true},
		{name: "a restricted server without a rule", settings: grouped, rules: whoMay, person: identity.Principal{ID: "mock:eva"}, server: "deploy"},
		{name: "a restricted server with a rule", settings: grouped, rules: whoMay, person: identity.Principal{ID: "mock:ann", Groups: []string{"sre"}}, server: "deploy", allowed: true},
		{name: "a rule for one person", settings: grouped, rules: whoMay, person: identity.Principal{ID: "mock:kim"}, server: "deploy", allowed: true},
		{name: "a rule that leaves one person out", settings: grouped, rules: whoMay, person: identity.Principal{ID: "mock:kim"}, server: "docs"},
		{name: "a server in no group", settings: grouped, rules: whoMay, person: identity.Principal{ID: "mock:ann", Groups: []string{"sre"}}, server: "other"},
		{name: "groups and no rules: nobody", settings: grouped, person: identity.Principal{ID: "mock:eva"}, server: "docs"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			engine := policy.New()
			if tc.rules != "" {
				engine = policytest.Engine(t, tc.rules)
			}

			if got := access.New(tc.settings, engine).Allows(tc.person, tc.server); got != tc.allowed {
				t.Errorf("Allows = %v, want %v", got, tc.allowed)
			}
		})
	}
}

// A rule can pick who a person's token is for. It can't pick a way to sign
// in that the server isn't configured for: the gateway has no other
// credentials, so the call is refused and the error names both sides.
func TestRoute(t *testing.T) {
	t.Parallel()

	settings := config.MCP{Servers: map[string]config.MCPServer{
		"deploy": {Auth: config.MCPAuthExchange}, "docs": {Auth: config.MCPAuthService}, "plain": {},
	}}

	const routes = `policy test.server: GatewayServerRoute@1

when server.name == "deploy" and "sre" in user.groups {
  via(reason: act_as_the_person, auth: "exchange", audience: "api://deploy")
}

when server.name == "docs" and "sre" in user.groups {
  via(reason: mistake, auth: "user")
}

when server.name == "plain" and "sre" in user.groups {
  via(reason: mistake, auth: "none", audience: "api://plain")
}
`

	sre := access.UserOf("mock:ann", "ann", []string{"sre"})

	cases := []struct {
		name   string
		user   policy.User
		server string
		want   access.Route
		fails  string
	}{
		{name: "no rule: the configuration decides", user: access.UserOf("mock:eva", "eva", nil), server: "deploy"},
		{name: "a rule names the audience", user: sre, server: "deploy", want: access.Route{Audience: "api://deploy", Reason: "act_as_the_person", Rule: "a.sigil:4"}},
		{name: "a rule for another way to sign in", user: sre, server: "docs", fails: "with `auth: user`, and the server is configured for `auth: service`"},
		{name: "an audience where nothing is exchanged", user: sre, server: "plain", fails: "names an audience"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got, routeErr := access.New(settings, policytest.Engine(t, routes)).Route(t.Context(), tc.user, tc.server)
			if tc.fails != "" {
				if routeErr == nil || !strings.Contains(routeErr.Display(), tc.fails) || !strings.Contains(routeErr.Display(), "mcp.servers."+tc.server+".auth") {
					t.Fatalf("Route = %+v, %v; want an error with %q and the setting", got, routeErr, tc.fails)
				}

				return
			}

			if routeErr != nil || got != tc.want {
				t.Errorf("Route = %+v, %v; want %+v", got, routeErr, tc.want)
			}
		})
	}

	// Rules that can't be evaluated refuse the call.
	ended, cancel := context.WithCancel(t.Context())
	cancel()

	if _, routeErr := access.New(settings, policytest.Engine(t, routes)).Route(ended, sre, "deploy"); routeErr == nil {
		t.Error("a call went on without its rules")
	}
}
