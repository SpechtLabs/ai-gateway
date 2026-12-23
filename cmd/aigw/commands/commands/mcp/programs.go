package mcp

import (
	"fmt"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
)

func newProgramsCommand(opts *options) *cobra.Command {
	var user string

	cmd := &cobra.Command{
		Use:   "programs",
		Short: "List the programs you allowed to use MCP servers",
		Long: "List the programs that signed in to an MCP server by themselves and may use\n" +
			"it in your name: coding agents and editors that opened a page of the gateway,\n" +
			"where you said yes. Each line is one program at one server, with when it was\n" +
			"last used and when it has to ask again.\n\n" +
			"`--user` shows somebody else's, which needs the viewer role. `aigw mcp forget`\n" +
			"takes one away.",
		Example: "  aigw mcp programs\n  aigw mcp programs --user entra:0f6c2a",
		Args:    support.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, clientErr := opts.client(cmd)
			if clientErr != nil {
				return clientErr
			}

			list, listErr := client.ClientGrants(cmd.Context(), user)
			if listErr != nil {
				return listErr
			}

			return support.Emit(cmd, list, programsText(list))
		},
	}

	cmd.Flags().StringVar(&user, "user", "", "the ID of another person, from `aigw users list`")

	return cmd
}

func programsText(list v1alpha1.ClientGrantList) string {
	if !list.Enabled {
		return "Programs can't sign in by themselves at this gateway.\nAn administrator turns it on with `mcp.clients.signIn`."
	}

	if len(list.Items) == 0 {
		return "No program is allowed."
	}

	var written, text strings.Builder

	table := tabwriter.NewWriter(&written, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(table, "ID\tPROGRAM\tSERVER\tALLOWED\tLAST USED\tASKS AGAIN")

	for _, item := range list.Items {
		_, _ = fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%s\t%s\n", item.ID, printable(item.Client), item.Server,
			item.CreatedAt.UTC().Format("2006-01-02"), item.UsedAt.UTC().Format("2006-01-02 15:04"), item.ExpiresAt.UTC().Format("2006-01-02"))
	}

	_ = table.Flush()

	for row := range strings.Lines(written.String()) {
		text.WriteString(strings.TrimRight(row, " \n") + "\n")
	}

	text.WriteString("\n`aigw mcp forget <id>` takes one away.")

	return text.String()
}

func newForgetCommand(opts *options) *cobra.Command {
	return &cobra.Command{
		Use:   "forget <id>",
		Short: "Take a program's access to an MCP server away",
		Long: "Take away what you allowed a program: it can no longer use the server in your\n" +
			"name. What it holds stops working within seconds, on every copy of it that\n" +
			"signed in with that answer, and it has to ask again.\n\n" +
			"Your own sign-in at the server stays: `aigw mcp disconnect` removes that.\n" +
			"Admins take away anybody's, and the audit log names them.",
		Example: "  aigw mcp forget 0196f3a2-7c10-7d4e-9b3a-5e6f7a8b9c00",
		Args:    support.Args(1, 1, "one ID, from `aigw mcp programs`"),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, clientErr := opts.client(cmd)
			if clientErr != nil {
				return clientErr
			}

			gone, endErr := client.EndClientGrant(cmd.Context(), args[0])
			if endErr != nil {
				return endErr
			}

			return support.Emit(cmd, gone, fmt.Sprintf("%s can no longer use %s. It has to ask again.", printable(gone.Client), gone.Server))
		},
	}
}
