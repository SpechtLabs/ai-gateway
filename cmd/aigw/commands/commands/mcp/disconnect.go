package mcp

import (
	"strings"

	"github.com/spf13/cobra"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
)

func newDisconnectCommand(opts *options) *cobra.Command {
	var order v1alpha1.ToolDisconnectionOrder

	cmd := &cobra.Command{
		Use:   "disconnect [server]",
		Short: "Remove a sign-in at an MCP server",
		Long: "Remove your sign-in at an MCP server.\n\n" +
			"The gateway deletes what it keeps for you at once, so no coding agent can use\n" +
			"the server as you any more, in any session. It also asks the server to stop\n" +
			"accepting the sign-in. Not every server has a way to hear that: the command\n" +
			"says whether it did. If not, the server still lists the gateway among the apps\n" +
			"you allowed, and only you can remove it there.\n\n" +
			"Admins cut somebody else off with `--user`: from one server, or from all of\n" +
			"them without a server. Besides deleting the sign-ins, every replica closes what\n" +
			"the person has open there within 2 seconds. They can connect again afterwards.\n" +
			"To keep them out, block them, or take the server out of their groups.",
		Example: "  aigw mcp disconnect github\n" +
			"  aigw mcp disconnect github --user entra:0f6c2a --reason \"Laptop stolen\"\n" +
			"  aigw mcp disconnect --user entra:0f6c2a",
		Args: support.Args(0, 1, "the name of one server, from `aigw mcp list`"),
		RunE: func(cmd *cobra.Command, args []string) error {
			if order.User != "" {
				if len(args) == 1 {
					order.Server = args[0]
				}

				return runCutOff(cmd, opts, order)
			}

			if len(args) == 0 {
				return support.Usage("No server named.", "Name the server to remove your sign-in from, as `aigw mcp list` shows it.", "To cut somebody else off from every server, add `--user`.")
			}

			if order.Reason != "" {
				return support.Usage("`--reason` only goes with `--user`.", "Leave it out to remove your own sign-in.")
			}

			return runDisconnect(cmd, opts, args[0])
		},
	}

	cmd.Flags().StringVar(&order.User, "user", "", "the ID of the person to cut off, for admins")
	cmd.Flags().StringVar(&order.Reason, "reason", "", "why, for the audit log (with --user)")

	return cmd
}

// runCutOff removes somebody else's sign-ins.
func runCutOff(cmd *cobra.Command, opts *options, order v1alpha1.ToolDisconnectionOrder) error {
	client, clientErr := opts.client(cmd)
	if clientErr != nil {
		return clientErr
	}

	done, cutErr := client.DisconnectPerson(cmd.Context(), order)
	if cutErr != nil {
		return cutErr
	}

	where := "every MCP server"
	if order.Server != "" {
		where = order.Server
	}

	var text strings.Builder

	text.WriteString("Cut " + order.User + " off from " + where + ". Every replica closes what they have open there within 2 seconds.\n")

	if len(done.Removed) == 0 {
		text.WriteString("They had no sign-in to delete.")
	}

	for _, removed := range done.Removed {
		line := "Deleted their sign-in at " + removed.Server + ", and the server confirmed that it no longer accepts it."
		if !removed.Revoked {
			line = "Deleted their sign-in at " + removed.Server + ". The server did not confirm: their consent still stands there, and only they can remove it."
		}

		text.WriteString(line + "\n")
	}

	return support.Emit(cmd, done, strings.TrimSuffix(text.String(), "\n"))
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
