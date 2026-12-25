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
		{name: "the older transport", mcp: config.MCP{Servers: map[string]config.MCPServer{"docs": {URL: good.URL, Transport: "sse"}}}},
		{name: "a transport that starts a program", mcp: config.MCP{Servers: map[string]config.MCPServer{"docs": {URL: good.URL, Transport: "stdio"}}}, want: "there is no `stdio`"},
		{name: "a credential nothing sends", mcp: config.MCP{Servers: map[string]config.MCPServer{"docs": {URL: good.URL, Credential: "env://TOKEN"}}}, want: "or remove its `credential`"},
		{name: "service without a credential", mcp: config.MCP{Servers: map[string]config.MCPServer{"docs": {URL: good.URL, Auth: "service"}}}, want: "Set `mcp.servers.docs`.credential"},
		{name: "a way to sign in nobody knows", mcp: config.MCP{Servers: map[string]config.MCPServer{"docs": {URL: good.URL, Auth: "passthrough"}}}, want: "Set `mcp.servers.docs`.auth"},
		{name: "a token the gateway signs", mcp: config.MCP{Servers: map[string]config.MCPServer{"docs": {URL: good.URL, Auth: "signed", Signed: config.MCPSigned{Audience: "urn:docs", Groups: true}}}}},
		{name: "signed with a credential", mcp: config.MCP{Servers: map[string]config.MCPServer{"docs": {URL: good.URL, Auth: "signed", Credential: "env://TOKEN"}}}, want: "the gateway signs with a key of its own"},
		{name: "what a signed token says, without signing", mcp: config.MCP{Servers: map[string]config.MCPServer{"docs": {URL: good.URL, Signed: config.MCPSigned{Groups: true}}}}, want: "or remove its `signed`"},
		{name: "a token exchange", mcp: config.MCP{Servers: map[string]config.MCPServer{"docs": {URL: good.URL, Auth: "exchange", Exchange: config.MCPExchange{TokenURL: "https://sso.example.com/token", Audience: "docs"}}}}},
		{name: "on behalf of, at Entra", mcp: config.MCP{Servers: map[string]config.MCPServer{"docs": {URL: good.URL, Auth: "exchange", Exchange: config.MCPExchange{
			TokenURL: "https://login.example.com/tenant/oauth2/v2.0/token", Flow: "on-behalf-of", ClientID: "gateway", ClientAssertion: "gcp-id://api://AzureADTokenExchange", Scope: "api://docs/.default"}}}}},
		{name: "on behalf of, without a client", mcp: config.MCP{Servers: map[string]config.MCPServer{"docs": {URL: good.URL, Auth: "exchange", Exchange: config.MCPExchange{
			TokenURL: "https://login.example.com/tenant/oauth2/v2.0/token", Flow: "on-behalf-of", Scope: "api://docs/.default"}}}}, want: "on-behalf-of flow needs all three"},
		{name: "an exchange for nothing", mcp: config.MCP{Servers: map[string]config.MCPServer{"docs": {URL: good.URL, Auth: "exchange", Exchange: config.MCPExchange{TokenURL: "https://sso.example.com/token"}}}}, want: "has to know what the token is for"},
		{name: "an exchange over http", mcp: config.MCP{Servers: map[string]config.MCPServer{"docs": {URL: good.URL, Auth: "exchange", Exchange: config.MCPExchange{TokenURL: "http://sso.example.com/token", Audience: "docs"}}}}, want: "exchange.tokenUrl"},
		{name: "an exchange over http, in development", development: true, mcp: config.MCP{Servers: map[string]config.MCPServer{"docs": {URL: good.URL, Auth: "exchange", Exchange: config.MCPExchange{TokenURL: "http://sso.example.com/token", Audience: "docs"}}}}},
		{name: "two proofs of the client", mcp: config.MCP{Servers: map[string]config.MCPServer{"docs": {URL: good.URL, Auth: "exchange", Exchange: config.MCPExchange{
			TokenURL: "https://sso.example.com/token", Audience: "docs", ClientAssertion: "gcp-id://a", ClientSecret: "gcp-sm://b"}}}}, want: "not both"},
		{name: "a flow nobody knows", mcp: config.MCP{Servers: map[string]config.MCPServer{"docs": {URL: good.URL, Auth: "exchange", Exchange: config.MCPExchange{TokenURL: "https://sso.example.com/token", Flow: "magic", Audience: "docs"}}}}, want: "`token-exchange` or `on-behalf-of`"},
		{name: "an exchange without exchanging", mcp: config.MCP{Servers: map[string]config.MCPServer{"docs": {URL: good.URL, Exchange: config.MCPExchange{Scope: "x"}}}}, want: "or remove its `exchange`"},
		{name: "programs that sign in", mcp: config.MCP{Servers: map[string]config.MCPServer{"docs": good}, Clients: config.MCPClients{SignIn: true, Keep: 24 * time.Hour,
			Known:        []config.MCPClient{{ID: "gemini-cli", Name: "Gemini CLI", Redirects: []string{"http://localhost/oauth/callback"}}},
			Registration: config.MCPRegistration{Enabled: true, Redirects: []string{"cursor://anysphere.cursor-mcp/oauth/callback"}}}}},
		{name: "a limit of calls for every server and another for one", mcp: config.MCP{CallsPerMinute: 60, Servers: map[string]config.MCPServer{"docs": {URL: good.URL, CallsPerMinute: new(0)}}}},
		{name: "a limit below nothing", mcp: config.MCP{CallsPerMinute: -1, Servers: map[string]config.MCPServer{"docs": good}}, want: "`mcp.callsPerMinute` to a number of calls"},
		{name: "a server's limit below nothing", mcp: config.MCP{Servers: map[string]config.MCPServer{"docs": {URL: good.URL, CallsPerMinute: new(-5)}}}, want: "`mcp.servers.docs.callsPerMinute`"},
		{name: "a public server in an open registry", mcp: config.MCP{Servers: map[string]config.MCPServer{"docs": {URL: good.URL, Listed: "public"}}, Registry: config.MCPRegistry{Anonymous: true}}},
		{name: "a public server in a closed registry", mcp: config.MCP{Servers: map[string]config.MCPServer{"docs": {URL: good.URL, Listed: "public"}}}, want: "`mcp.registry.anonymous` is off"},
		{name: "an open registry without a public server", mcp: config.MCP{Servers: map[string]config.MCPServer{"docs": good}, Registry: config.MCPRegistry{Anonymous: true}}, want: "no server has `listed: public`"},
		{name: "a server listed for nobody known", mcp: config.MCP{Servers: map[string]config.MCPServer{"docs": {URL: good.URL, Listed: "everyone"}}}, want: "`mcp.servers.docs.listed` to `public`"},
		{name: "programs without the sign-in", mcp: config.MCP{Servers: map[string]config.MCPServer{"docs": good}, Clients: config.MCPClients{Registration: config.MCPRegistration{Enabled: true}}}, want: "`mcp.clients.signIn` is off"},
		{name: "a sign-in without a server", mcp: config.MCP{Clients: config.MCPClients{SignIn: true}}, want: "`mcp.servers` is empty"},
		{name: "a sign-in without a database", noDatabase: true, mcp: config.MCP{Servers: map[string]config.MCPServer{"docs": {URL: good.URL, Tools: "open"}}, Clients: config.MCPClients{SignIn: true}}, want: "`mcp.clients.signIn` needs `store.postgres`"},
		{name: "a yes that ends before the first renewal", mcp: config.MCP{Servers: map[string]config.MCPServer{"docs": good}, Clients: config.MCPClients{SignIn: true, Keep: time.Minute}}, want: "Set `mcp.clients.keep`"},
		{name: "a program without a name", mcp: config.MCP{Servers: map[string]config.MCPServer{"docs": good}, Clients: config.MCPClients{SignIn: true, Known: []config.MCPClient{{ID: "x", Redirects: []string{"http://localhost/cb"}}}}}, want: "an `id` and a `name`"},
		{name: "a program with an address as ID", mcp: config.MCP{Servers: map[string]config.MCPServer{"docs": good}, Clients: config.MCPClients{SignIn: true, Known: []config.MCPClient{{ID: "https://a.example/c.json", Name: "A", Redirects: []string{"http://localhost/cb"}}}}}, want: "Pick another"},
		{name: "a program without a redirect address", mcp: config.MCP{Servers: map[string]config.MCPServer{"docs": good}, Clients: config.MCPClients{SignIn: true, Known: []config.MCPClient{{ID: "x", Name: "X"}}}}, want: "at least one address under `redirects`"},
		{name: "a redirect over plain http", mcp: config.MCP{Servers: map[string]config.MCPServer{"docs": good}, Clients: config.MCPClients{SignIn: true, Known: []config.MCPClient{{ID: "x", Name: "X", Redirects: []string{"http://x.example/cb"}}}}}, want: "has the redirect address"},
		{name: "a script as registrable address", mcp: config.MCP{Servers: map[string]config.MCPServer{"docs": good}, Clients: config.MCPClients{SignIn: true, Registration: config.MCPRegistration{Enabled: true, Redirects: []string{"javascript:alert(1)"}}}}, want: "`mcp.clients.registration.redirects` has"},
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
