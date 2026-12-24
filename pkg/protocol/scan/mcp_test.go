package scan_test

import (
	"strconv"
	"strings"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/protocol/scan"
)

func TestMCPServers(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		tools  string
		remote string
		want   string
	}{
		{name: "no tools", tools: `[]`},
		{name: "tools of the client itself", tools: `[{"name":"Bash"},{"name":"mcp"},{"name":"mcpserver_tool"}]`},
		{name: "two underscores", tools: `[{"name":"mcp__github__create_issue"},{"name":"mcp__github__list"},{"name":"mcp__my_notes__add"}]`, want: "github my_notes"},
		{name: "one underscore", tools: `[{"name":"mcp_linear_create_issue"},{"name":"mcp_docs-internal_search"}]`, want: "docs-internal linear"},
		{name: "function tools", tools: `[{"type":"function","function":{"name":"mcp__jira__search"}},{"type":"function","name":"mcp__wiki__read"}]`, want: "jira wiki"},
		{name: "a server the provider connects to", tools: `[{"type":"mcp","server_label":"deepwiki","server_url":"https://mcp.example.com/mcp"}]`, want: "deepwiki@https://mcp.example.com/mcp"},
		{name: "a connector of the provider", tools: `[{"type":"mcp","server_label":"github","connector_id":"connector_mail"}]`, want: "github@provider"},
		{name: "servers beside the tools", tools: `[{"type":"mcp_toolset","mcp_server_name":"crm"}]`, remote: `[{"type":"url","name":"crm","url":"https://crm.example.com/sse"}]`, want: "crm@https://crm.example.com/sse"},
		{name: "a name without a server", tools: `[{"name":"mcp__"},{"name":"mcp_"}]`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var got []string

			for _, server := range scan.MCPServers(gjson.Parse(tc.tools).Array(), gjson.Parse(tc.remote).Array()...) {
				name := server.Name
				if server.URL != "" {
					name += "@" + server.URL
				}

				if server.Remote && server.URL == "" {
					name += "@provider"
				}

				got = append(got, name)
			}

			if strings.Join(got, " ") != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestMCPServersAreBounded(t *testing.T) {
	t.Parallel()

	var tools strings.Builder

	tools.WriteString("[")

	for index := range 500 {
		tools.WriteString(`{"name":"mcp__s` + strconv.Itoa(index) + `__tool"},`)
	}

	tools.WriteString(`{"name":"last"}]`)

	if got := len(scan.MCPServers(gjson.Parse(tools.String()).Array())); got != 64 {
		t.Errorf("got %d servers, want the first 64", got)
	}
}

// A request of a coding client: some dozen tools of its own and those of a
// few servers.
func BenchmarkMCPServers(b *testing.B) {
	var body strings.Builder

	body.WriteString("[")

	for index := range 40 {
		body.WriteString(`{"name":"Tool` + strconv.Itoa(index) + `","description":"` + strings.Repeat("words ", 80) + `","input_schema":{"type":"object","properties":{"path":{"type":"string"}}}},`)
	}

	for index := range 60 {
		body.WriteString(`{"name":"mcp__server` + strconv.Itoa(index%4) + `__tool` + strconv.Itoa(index) + `","description":"` + strings.Repeat("words ", 80) + `","input_schema":{"type":"object"}},`)
	}

	body.WriteString(`{"name":"last"}]`)

	tools := gjson.Parse(body.String()).Array()

	b.ReportAllocs()

	for b.Loop() {
		if len(scan.MCPServers(tools)) != 4 {
			b.Fatal("want four servers")
		}
	}
}
