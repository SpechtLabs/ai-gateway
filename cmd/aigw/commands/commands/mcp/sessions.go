package mcp

import (
	"fmt"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
)

func newSessionsCommand(opts *options) *cobra.Command {
	return &cobra.Command{
		Use:   "sessions",
		Short: "List the sessions of MCP clients",
		Long: "List the sessions of MCP clients of the last 24 hours in which a tool was\n" +
			"called, the one with the newest call first: whose it is, at which server, with\n" +
			"which program, and how many calls it made. Needs the viewer role.\n\n" +
			"Only clients of an MCP revision before 2026-07-28 have sessions. Newer clients\n" +
			"send every request on its own: `aigw mcp calls` shows theirs, and `aigw mcp\n" +
			"disconnect --user` stops them.",
		Example: "  aigw mcp sessions\n  aigw mcp sessions --output json",
		Args:    support.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, clientErr := opts.client(cmd)
			if clientErr != nil {
				return clientErr
			}

			list, listErr := client.ToolSessions(cmd.Context())
			if listErr != nil {
				return listErr
			}

			return support.Emit(cmd, list, sessionsText(list))
		},
	}
}

func sessionsText(list v1alpha1.ToolSessionList) string {
	if len(list.Items) == 0 {
		return "No session called a tool in the last 24 hours."
	}

	var written, text strings.Builder

	table := tabwriter.NewWriter(&written, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(table, "SESSION\tUSER\tSERVER\tCLIENT\tLAST CALL\tCALLS\tDENIED\tSTATE")

	for _, item := range list.Items {
		who, standing := item.User, ""
		if item.UserName != "" {
			who = item.UserName
		}

		if item.Ended != nil {
			standing = "ended " + item.Ended.At.UTC().Format("15:04")
		}

		_, _ = fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%s\t%d\t%d\t%s\n", printable(item.Session), who, item.Server, printable(item.Client),
			item.Last.UTC().Format("2006-01-02 15:04:05"), item.Calls, item.Denied, standing)
	}

	_ = table.Flush()

	for row := range strings.Lines(written.String()) {
		text.WriteString(strings.TrimRight(row, " \n") + "\n")
	}

	text.WriteString("\n`aigw mcp end <session>` ends one.")

	return text.String()
}

func newEndCommand(opts *options) *cobra.Command {
	var order v1alpha1.ToolSessionEndOrder

	cmd := &cobra.Command{
		Use:   "end <session>",
		Short: "End one session of an MCP client",
		Long: "End one session of an MCP client.\n\n" +
			"Within 2 seconds every replica closes what the session has open and stops\n" +
			"accepting its ID. The client is told to start a new session, and most do so by\n" +
			"themselves: this stops a session that is stuck or runs away, and nobody for\n" +
			"good. The person keeps their sign-ins. To keep somebody out, use `aigw mcp\n" +
			"disconnect --user`, or block them.\n\n" +
			"The audit log names you and the person. Needs the admin role.",
		Example: "  aigw mcp end 0c1d7e52-6f0b-4a57-9d55-1f2f8c1b7a10 --reason \"Looping on delete_branch\"",
		Args:    support.Args(1, 1, "one session ID, from `aigw mcp sessions`"),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, clientErr := opts.client(cmd)
			if clientErr != nil {
				return clientErr
			}

			order.Session = args[0]

			ended, endErr := client.EndToolSession(cmd.Context(), order)
			if endErr != nil {
				return endErr
			}

			return support.Emit(cmd, ended, "Ended the session. Every replica closes what it has open within 2 seconds, and its ID is no longer accepted.")
		},
	}

	cmd.Flags().StringVar(&order.Reason, "reason", "", "why, for the audit log")

	return cmd
}

func newConnectionsCommand(opts *options) *cobra.Command {
	return &cobra.Command{
		Use:   "connections [server]",
		Short: "List who has a sign-in at MCP servers",
		Long: "List who has a sign-in at MCP servers: one line for every person and server,\n" +
			"with when they connected and when the gateway last renewed the sign-in. Name a\n" +
			"server to see only its people. No line has a token. Needs the viewer role.",
		Example: "  aigw mcp connections github",
		Args:    support.Args(0, 1, "the name of one server at most"),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, clientErr := opts.client(cmd)
			if clientErr != nil {
				return clientErr
			}

			key := ""
			if len(args) == 1 {
				key = args[0]
			}

			list, listErr := client.ToolConnections(cmd.Context(), key)
			if listErr != nil {
				return listErr
			}

			return support.Emit(cmd, list, connectionsText(list))
		},
	}
}

func connectionsText(list v1alpha1.PersonConnectionList) string {
	if len(list.Items) == 0 {
		return "Nobody has a sign-in there."
	}

	var written, text strings.Builder

	table := tabwriter.NewWriter(&written, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(table, "SERVER\tUSER\tNAME\tCONNECTED\tRENEWED\tSTATE")

	for _, item := range list.Items {
		standing := "connected"
		if item.Lost {
			standing = "lost: the server no longer accepts it"
		}

		_, _ = fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%s\t%s\n", item.Server, item.User, item.UserName,
			item.ConnectedAt.UTC().Format("2006-01-02 15:04"), item.RenewedAt.UTC().Format("2006-01-02 15:04"), standing)
	}

	_ = table.Flush()

	for row := range strings.Lines(written.String()) {
		text.WriteString(strings.TrimRight(row, " \n") + "\n")
	}

	if list.Truncated {
		text.WriteString("\nThere are more than these. Name a server to see all of its people.\n")
	}

	return strings.TrimSuffix(text.String(), "\n")
}
