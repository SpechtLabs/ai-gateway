package access_test

import (
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/identity"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/access"
)

func TestAllows(t *testing.T) {
	t.Parallel()

	grouped := config.MCP{
		Groups: map[string][]string{"common": {"docs", "git*"}, "production": {"deploy"}},
		Access: config.MCPAccess{
			Default: []string{"common"}, Restricted: []string{"production"},
			Grants: []config.MCPGrant{{Group: "sre", Servers: []string{"common", "production"}}, {User: "mock:kim", Servers: []string{"production"}}},
		},
	}

	cases := []struct {
		name     string
		settings config.MCP
		person   identity.Principal
		server   string
		allowed  bool
	}{
		{name: "no groups: open to all", person: identity.Principal{ID: "mock:eva"}, server: "anything", allowed: true},
		{name: "the default group", settings: grouped, person: identity.Principal{ID: "mock:eva"}, server: "github", allowed: true},
		{name: "a restricted server without a grant", settings: grouped, person: identity.Principal{ID: "mock:eva"}, server: "deploy"},
		{name: "a restricted server with a grant", settings: grouped, person: identity.Principal{ID: "mock:ann", Groups: []string{"sre"}}, server: "deploy", allowed: true},
		{name: "a grant to one person", settings: grouped, person: identity.Principal{ID: "mock:kim"}, server: "deploy", allowed: true},
		{name: "a grant replaces the default", settings: grouped, person: identity.Principal{ID: "mock:kim"}, server: "docs"},
		{name: "a server in no group", settings: grouped, person: identity.Principal{ID: "mock:ann", Groups: []string{"sre"}}, server: "other"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := access.New(tc.settings).Allows(tc.person, tc.server); got != tc.allowed {
				t.Errorf("Allows = %v, want %v", got, tc.allowed)
			}
		})
	}
}
