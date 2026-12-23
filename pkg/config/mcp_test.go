package config_test

import (
	"strings"
	"testing"
	"time"

	"github.com/spechtlabs/ai-gateway/pkg/config"
)

func TestMCPSettings(t *testing.T) {
	t.Parallel()

	good := config.MCPServer{URL: "https://mcp.example.com/mcp"}

	cases := []struct {
		name        string
		mcp         config.MCP
		development bool
		// noDatabase leaves `store.postgres` out.
		noDatabase bool
		// want is a part of the problem. Empty means that `mcp` has none.
		want string
	}{
		{name: "nothing"},
		{name: "a server", mcp: config.MCP{Servers: map[string]config.MCPServer{"docs": good}}},
		{name: "a shared credential", mcp: config.MCP{Servers: map[string]config.MCPServer{"docs": {URL: good.URL, Auth: "service", Credential: "gcp-sm://mcp-docs", Header: "X-Api-Key"}}}},
		{name: "groups and grants", mcp: config.MCP{
			Servers: map[string]config.MCPServer{"docs": good}, Groups: map[string][]string{"common": {"doc*"}},
			Access: config.MCPAccess{Default: []string{"common"}, Grants: []config.MCPGrant{{Group: "sre", Servers: []string{"common"}}}},
		}},
		{name: "a private server over http", mcp: config.MCP{Servers: map[string]config.MCPServer{"inner": {URL: "http://mcp.internal:8080/mcp", Private: true}}}},
		{name: "http in development", development: true, mcp: config.MCP{Servers: map[string]config.MCPServer{"mock": {URL: "http://mock:9000/mcp/modern"}}}},

		{name: "open tools without a database", noDatabase: true, mcp: config.MCP{Servers: map[string]config.MCPServer{"docs": {URL: good.URL, Tools: "open"}}}},
		{name: "pinned tools without a database", noDatabase: true, mcp: config.MCP{Servers: map[string]config.MCPServer{"docs": good}}, want: "set `mcp.servers.docs`.tools to `open`"},
		{name: "tools nobody knows", mcp: config.MCP{Servers: map[string]config.MCPServer{"docs": {URL: good.URL, Tools: "perUser"}}}, want: "Set `mcp.servers.docs`.tools to `pinned` or `open`"},

		{name: "a key with an underscore", mcp: config.MCP{Servers: map[string]config.MCPServer{"my_docs": good}}, want: "Rename `mcp.servers.my_docs`"},
		{name: "a key that is too long", mcp: config.MCP{Servers: map[string]config.MCPServer{"seventeen-letters": good}}, want: "Rename `mcp.servers.seventeen-letters`"},
		{name: "no address", mcp: config.MCP{Servers: map[string]config.MCPServer{"docs": {}}}, want: "Set `mcp.servers.docs`.url"},
		{name: "an address with a user", mcp: config.MCP{Servers: map[string]config.MCPServer{"docs": {URL: "https://me:pw@mcp.example.com/mcp"}}}, want: "without a user or a fragment"},
		{name: "http to the internet", mcp: config.MCP{Servers: map[string]config.MCPServer{"docs": {URL: "http://mcp.example.com/mcp"}}}, want: "Use https in `mcp.servers.docs`.url"},
		{name: "another scheme", development: true, mcp: config.MCP{Servers: map[string]config.MCPServer{"docs": {URL: "file:///etc/passwd"}}}, want: "Set `mcp.servers.docs`.url"},
		{name: "the older transport", mcp: config.MCP{Servers: map[string]config.MCPServer{"docs": {URL: good.URL, Transport: "sse"}}}, want: "can't be used yet"},
		{name: "an unknown transport", mcp: config.MCP{Servers: map[string]config.MCPServer{"docs": {URL: good.URL, Transport: "stdio"}}}, want: "Set `mcp.servers.docs`.transport"},
		{name: "a credential nothing sends", mcp: config.MCP{Servers: map[string]config.MCPServer{"docs": {URL: good.URL, Credential: "env://TOKEN"}}}, want: "or remove its `credential`"},
		{name: "service without a credential", mcp: config.MCP{Servers: map[string]config.MCPServer{"docs": {URL: good.URL, Auth: "service"}}}, want: "Set `mcp.servers.docs`.credential"},
		{name: "a way to sign in nobody knows", mcp: config.MCP{Servers: map[string]config.MCPServer{"docs": {URL: good.URL, Auth: "passthrough"}}}, want: "Set `mcp.servers.docs`.auth"},
		{name: "a negative time to keep calls", mcp: config.MCP{KeepCalls: -time.Hour}, want: "Set `mcp.keepCalls`"},
		{name: "a negative timeout", mcp: config.MCP{Servers: map[string]config.MCPServer{"docs": {URL: good.URL, Timeout: -time.Second}}}, want: "Set `mcp.servers.docs`.timeout"},
		{name: "a grant for nobody", mcp: config.MCP{Access: config.MCPAccess{Grants: []config.MCPGrant{{}}}}, want: "Give every entry in `mcp.access.grants`"},
		{name: "a group that doesn't exist", mcp: config.MCP{Access: config.MCPAccess{Default: []string{"common"}}}, want: "`mcp.access` names the group \"common\""},
		{name: "a malformed pattern", mcp: config.MCP{Groups: map[string][]string{"common": {"a**b["}}}, want: "the group \"common\" of `mcp.groups`"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			settings := &config.Config{MCP: tc.mcp, Development: tc.development}
			if !tc.noDatabase {
				settings.Store.Postgres.Address = "postgres:5432"
			}

			problems := ""
			if validateErr := settings.Validate(); validateErr != nil {
				problems = strings.Join(validateErr.Advice(), "\n")
			}

			if tc.want == "" && strings.Contains(problems, "mcp") {
				t.Fatalf("unexpected problem:\n%s", problems)
			}

			if !strings.Contains(problems, tc.want) {
				t.Fatalf("want %q in:\n%s", tc.want, problems)
			}
		})
	}
}
