package mcp

import (
	"fmt"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spf13/cobra"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
)

func newApproveCommand(opts *options) *cobra.Command {
	var all bool

	cmd := &cobra.Command{
		Use:   "approve <server> [tool...]",
		Short: "Let people use tools of an MCP server",
		Long: "Let people use tools of an MCP server, in the form the server offers now.\n\n" +
			"Read a tool with `aigw mcp review` first: its description is an instruction to\n" +
			"every model that sees it. Write a tool as `name@hash`, with the hash from the\n" +
			"review, to approve exactly what you read. If the server changed the tool in the\n" +
			"meantime, nothing happens to it and the command says so.\n\n" +
			"Approving a tool that is `gone` takes it away from people. `--all` approves\n" +
			"everything that waits. Every replica has the new list within seconds, and the\n" +
			"audit log names you and the tools. Needs the admin role.",
		Example: "  aigw mcp approve github create_issue@9f2c1a7be4d05c33\n" +
			"  aigw mcp approve github create_issue list_issues\n" +
			"  aigw mcp approve github --all",
		Args: support.Args(1, 2001, "the name of one server from `aigw mcp list`, then the tools"),
		RunE: func(cmd *cobra.Command, args []string) error { return runApprove(cmd, opts, args[0], args[1:], all) },
	}
	cmd.Flags().BoolVar(&all, "all", false, "approve every tool that waits")

	return cmd
}

// chosen turns what was named into the definitions to approve.
func chosen(review v1alpha1.ToolReview, named []string, all bool) ([]v1alpha1.ToolApprovalItem, humane.Error) {
	offered := make(map[string]v1alpha1.ReviewedTool, len(review.Tools))
	items := []v1alpha1.ToolApprovalItem{}

	for _, tool := range review.Tools {
		offered[tool.Name] = tool

		waits := tool.State == v1alpha1.ToolNew || tool.State == v1alpha1.ToolChanged || tool.State == v1alpha1.ToolGone
		if all && waits {
			items = append(items, v1alpha1.ToolApprovalItem{Name: tool.Name, Hash: hashOf(tool)})
		}
	}

	for _, argument := range named {
		name, hash, pinned := strings.Cut(argument, "@")

		tool, known := offered[name]
		if !known {
			return nil, humane.New(fmt.Sprintf("The server %s has no tool named %q.", review.Server, name),
				"List its tools with `aigw mcp review "+review.Server+"`. If the server added it a moment ago, add `--check`.")
		}

		if !pinned {
			hash = hashOf(tool)
		}

		items = append(items, v1alpha1.ToolApprovalItem{Name: name, Hash: hash})
	}

	return items, nil
}

// hashOf is the hash an approval names: of the offered form, or none for
// a tool the server dropped.
func hashOf(tool v1alpha1.ReviewedTool) string {
	if tool.Offered == nil {
		return ""
	}

	return tool.Offered.Hash
}

func runApprove(cmd *cobra.Command, opts *options, key string, named []string, all bool) error {
	if all == (len(named) > 0) {
		return humane.New("Name the tools to approve, or pass `--all`, not both.",
			"Run `aigw mcp review "+key+"` to see what waits.")
	}

	client, clientErr := opts.client(cmd)
	if clientErr != nil {
		return clientErr
	}

	review, readErr := client.ToolReview(cmd.Context(), key)
	if readErr != nil {
		return readErr
	}

	items, chooseErr := chosen(review, named, all)
	if chooseErr != nil {
		return chooseErr
	}

	if len(items) == 0 {
		return support.Emit(cmd, v1alpha1.ToolApprovalResult{Approved: []string{}, Changed: []string{}, Review: review}, "Nothing waits at "+key+".")
	}

	result, approveErr := client.ApproveTools(cmd.Context(), key, v1alpha1.ToolApproval{Tools: items})
	if approveErr != nil {
		return approveErr
	}

	// Approving that a tool is gone takes it away, and reads better so.
	dropped := map[string]bool{}
	for _, tool := range review.Tools {
		dropped[tool.Name] = tool.Offered == nil
	}

	approved, removed := []string{}, []string{}

	for _, name := range result.Approved {
		if dropped[name] {
			removed = append(removed, name)
		} else {
			approved = append(approved, name)
		}
	}

	lines := []string{}
	if len(approved) > 0 {
		lines = append(lines, fmt.Sprintf("Approved %d of %s: %s.", len(approved), key, strings.Join(approved, ", ")))
	}

	if len(removed) > 0 {
		lines = append(lines, "Took away what the server no longer offers: "+strings.Join(removed, ", ")+".")
	}

	if len(result.Changed) > 0 {
		lines = append(lines, "Not approved, because the server offers something else by now: "+strings.Join(result.Changed, ", ")+".",
			"Read them again with `aigw mcp review "+key+" <tool>`.")
	}

	return support.Emit(cmd, result, strings.Join(lines, "\n"))
}
