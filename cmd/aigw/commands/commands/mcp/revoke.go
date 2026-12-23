package mcp

import (
	"github.com/spf13/cobra"

	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
)

func newRevokeCommand(opts *options) *cobra.Command {
	return &cobra.Command{
		Use:   "revoke <server> <tool>",
		Short: "Take a tool of an MCP server away from people",
		Long: "Take a tool of an MCP server away from people.\n\n" +
			"The tool leaves everyone's list within seconds and new calls are refused, in\n" +
			"every session. A call that is already running finishes. The tool stays revoked\n" +
			"until somebody approves it again. The audit log names you and the tool. Needs\n" +
			"the admin role.\n\n" +
			"To stop one group from using a tool, or to stop calls with certain arguments,\n" +
			"write a rule of the kind `GatewayTool` instead.",
		Example: "  aigw mcp revoke github delete_repository",
		Args:    support.Args(2, 2, "the name of one server and one of its tools, from `aigw mcp review`"),
		RunE:    func(cmd *cobra.Command, args []string) error { return runRevoke(cmd, opts, args[0], args[1]) },
	}
}

func runRevoke(cmd *cobra.Command, opts *options, key, tool string) error {
	client, clientErr := opts.client(cmd)
	if clientErr != nil {
		return clientErr
	}

	revocation, revokeErr := client.RevokeTool(cmd.Context(), key, tool)
	if revokeErr != nil {
		return revokeErr
	}

	text := "Revoked " + tool + " of " + key + ". Nobody is offered it any more, and new calls are refused."
	if !revocation.Revoked {
		text = tool + " of " + key + " had no approval. Nothing changed."
	}

	return support.Emit(cmd, revocation, text)
}
