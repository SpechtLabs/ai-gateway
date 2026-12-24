package endpoint_test

import (
	"context"
	"sync"
	"testing"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/gateway/endpoint"
	"github.com/spechtlabs/ai-gateway/pkg/protocol/scan"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// noting is a request policy that keeps what it was shown.
type noting struct {
	mutex sync.Mutex
	seen  []scan.MCPServer
}

func (rules *noting) Check(_ context.Context, facts endpoint.Facts) ([]state.Finding, humane.Error, humane.Error) {
	rules.mutex.Lock()
	defer rules.mutex.Unlock()

	rules.seen = facts.MCP

	return nil, nil, nil
}

// The request policy is shown the MCP servers behind the tools of a
// request, and those the provider is asked to connect to.
func TestThePolicySeesTheMCPServersOfARequest(t *testing.T) {
	t.Parallel()

	rules := &noting{}
	gateway := newGateway(t, respond(200, "application/json", messagesAnswer), endpoint.WithRules(rules))

	body := `{"model":"opus","max_tokens":16,"messages":[{"role":"user","content":"hello"}],` +
		`"tools":[{"name":"Bash","input_schema":{"type":"object"}},{"name":"mcp__github__create_issue","input_schema":{"type":"object"}},{"name":"mcp__docs__search","input_schema":{"type":"object"}}],` +
		`"mcp_servers":[{"type":"url","name":"crm","url":"https://crm.example.com/mcp"}]}`

	if got := gateway.post(t, "engineer", body); got.Code != 200 {
		t.Fatalf("status = %d: %s", got.Code, got.Body.String())
	}

	want := []scan.MCPServer{{Name: "crm", URL: "https://crm.example.com/mcp", Remote: true}, {Name: "docs"}, {Name: "github"}}

	rules.mutex.Lock()
	defer rules.mutex.Unlock()

	if len(rules.seen) != len(want) {
		t.Fatalf("the policy saw %+v, want %+v", rules.seen, want)
	}

	for index, server := range want {
		if rules.seen[index] != server {
			t.Errorf("the policy saw %+v, want %+v", rules.seen, want)
		}
	}
}
