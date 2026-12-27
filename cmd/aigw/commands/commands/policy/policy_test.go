package policy_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	policycmd "github.com/spechtlabs/ai-gateway/cmd/aigw/commands/commands/policy"
	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
)

const (
	defaults = "../../../../../policies"
	planned  = "../../../../../pkg/guard/policy/testdata/plan"
)

// execute runs the command below a root with the global flags, as aigw does.
func execute(args ...string) (string, error) {
	root := &cobra.Command{Use: "aigw", SilenceErrors: true, SilenceUsage: true}
	support.AddGlobalFlags(root)
	root.AddCommand(policycmd.NewCommand())

	var output bytes.Buffer

	root.SetOut(&output)
	root.SetErr(&output)
	root.SetArgs(append([]string{"policy"}, args...))

	executeErr := root.ExecuteContext(context.Background())

	return output.String(), executeErr
}

func TestVerbs(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	write := func(name, text string) string {
		path := filepath.Join(directory, name)
		if writeErr := os.WriteFile(path, []byte(text), 0o600); writeErr != nil {
			t.Fatal(writeErr)
		}

		return path
	}

	broken := write("broken.sigil", "policy gateway.request: GatewayRequest@1\nwhen client.nme == \"x\" { deny(reason: not_allowed, message: \"m\") }\n")
	input := write("input.json", `{"client":{"name":"claude-code","version":"2.1.99"},"request":{"format":"messages"}}`)
	person := write("person.json", `{"user":{"id":"entra:eva","groups":["engineering"]}}`)
	request := filepath.Join(planned, "request")
	brokenTool := write("tool.sigil", "policy gateway.tool: GatewayTool@1\nwhen tool.readonly { deny(reason: not_allowed, message: \"m\") }\n")
	call := write("call.json", `{"server":{"name":"github"},"tool":{"name":"merge_pull_request"},"call":{"arguments":{"base":"main"}}}`)
	tool := filepath.Join(planned, "tool")

	cases := []struct {
		name  string
		args  []string
		want  string
		fails string
	}{
		{name: "check the defaults", args: []string{"check", defaults}},
		{name: "check a typo", args: []string{"check", broken}, fails: "nme"},
		{name: "test the defaults", args: []string{"test", defaults}, want: "46 cases passed in 8 files"},
		{name: "explain a policy of the one tree", args: []string{"explain", "--policy", "gateway.budget", defaults}, want: "engineering_plan"},
		{name: "eval a policy of the one tree", args: []string{"eval", "--policy", "gateway.access", "--input", person, defaults}, want: "engineering_builds_with_it"},
		{name: "pack the defaults", args: []string{"pack", defaults, "--out", filepath.Join(directory, "policies.zip")}, want: "with policies of GatewayAccess, GatewayBudget, GatewayModel, GatewayRequest, GatewayServerRoute, GatewayTool, GatewayTranslation, SecretFinding."},
		{name: "pack a tree with a typo", args: []string{"pack", directory}, fails: "don't compile"},
		{name: "pack without a directory", args: []string{"pack"}, fails: "directory"},
		{name: "test with the real host function", args: []string{"test", planned}, want: "24 cases passed in 3 files"},
		{name: "eval", args: []string{"eval", "--policy", "gateway.request", "--input", input, request}, want: "client_too_old"},
		{name: "eval as JSON", args: []string{"eval", "--policy", "gateway.request", "--input", input, "--output", "json", request}, want: `"deny"`},
		{name: "check a typo in a tool policy", args: []string{"check", brokenTool}, fails: "readonly"},
		{name: "eval a tool", args: []string{"eval", "--policy", "gateway.tool", "--input", call, tool}, want: "Merging to main goes through the merge queue."},
		{name: "eval a tool as JSON", args: []string{"eval", "--policy", "gateway.tool", "--input", call, "--output", "json", tool}, want: `"tool_not_allowed"`},
		{name: "help names the gateway", args: []string{"check", "--help"}, want: "aigw policy check"},
		{name: "unknown verb", args: []string{"bogus"}, fails: "bogus"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			output, executeErr := execute(tc.args...)

			problem := ""
			if executeErr != nil {
				problem = executeErr.Error()
			}

			if (executeErr != nil) != (tc.fails != "") || !strings.Contains(output+problem, tc.fails) || !strings.Contains(output, tc.want) {
				t.Errorf("error %q, output\n%s", problem, output)
			}
		})
	}
}
