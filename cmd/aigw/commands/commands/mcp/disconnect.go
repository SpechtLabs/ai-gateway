package mcp

import (
	"github.com/spf13/cobra"

	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
)

func newDisconnectCommand(opts *options) *cobra.Command {
	return &cobra.Command{
		Use:   "disconnect <server>",
		Short: "Remove your sign-in at an MCP server",
		Long: "Remove your sign-in at an MCP server.\n\n" +
			"The gateway deletes what it keeps for you at once, so no coding agent can use\n" +
			"the server as you any more, in any session. It also asks the server to stop\n" +
			"accepting the sign-in. Not every server has a way to hear that: the command\n" +
			"says whether it did. If not, the server still lists the gateway among the apps\n" +
			"you allowed, and only you can remove it there.",
		Example: "  aigw mcp disconnect github",
		Args:    support.Args(1, 1, "the name of one server, from `aigw mcp list`"),
		RunE:    func(cmd *cobra.Command, args []string) error { return runDisconnect(cmd, opts, args[0]) },
	}
}

func runDisconnect(cmd *cobra.Command, opts *options, key string) error {
	client, clientErr := opts.client(cmd)
	if clientErr != nil {
		return clientErr
	}

	end, endErr := client.DisconnectToolServer(cmd.Context(), key)
	if endErr != nil {
		return endErr
	}

	text := "Disconnected " + key + ". The gateway deleted your sign-in, and the server confirmed that it no longer accepts it."

	switch {
	case !end.Removed:
		text = "You weren't connected to " + key + ". Nothing changed."
	case !end.Revoked:
		text = "Disconnected " + key + ". The gateway deleted your sign-in.\n" +
			"The server has no way to take the permission back from here: it still lists the\n" +
			"gateway among the apps you allowed. Remove it in your account settings there if\n" +
			"you want it gone too."
	}

	if emitErr := support.Emit(cmd, end, text); emitErr != nil {
		return emitErr
	}

	return nil
}
