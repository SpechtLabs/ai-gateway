package mcp

import (
	"fmt"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
)

// word is a state as the web UI names it.
func word(status string) string {
	switch status {
	case v1alpha1.ToolServerConnected:
		return "connected"
	case v1alpha1.ToolServerNotConnected:
		return "not connected"
	case v1alpha1.ToolServerExpired:
		return "sign-in ended"
	default:
		return "ready"
	}
}

func newGetCommand(opts *options) *cobra.Command {
	return &cobra.Command{
		Use:     "get",
		Aliases: []string{"list", "ls", "status"},
		Short:   "List the MCP servers you can use, and whether you are connected",
		Long: "List the MCP servers you can use, and whether you are connected.\n\n" +
			"A server that is `ready` needs nothing from you. One that is `not connected`\n" +
			"wants your own account: run `aigw mcp connect` with its name. `sign-in ended`\n" +
			"means the server stopped accepting the sign-in the gateway had for you, and\n" +
			"connecting again fixes it.\n\n" +
			"ADDRESS is what a coding agent connects to. `aigw setup` writes it there.",
		Example: "  aigw mcp list\n" +
			"  aigw mcp get --output json",
		Args: support.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return runGet(cmd, opts) },
	}
}

func runGet(cmd *cobra.Command, opts *options) error {
	client, clientErr := opts.client(cmd)
	if clientErr != nil {
		return clientErr
	}

	list, listErr := client.ToolServers(cmd.Context())
	if listErr != nil {
		return listErr
	}

	var text strings.Builder

	table := tabwriter.NewWriter(&text, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(table, "NAME\tSTATUS\tADDRESS\tTITLE")

	waiting := []string{}

	for _, server := range list.Items {
		_, _ = fmt.Fprintf(table, "%s\t%s\t%s\t%s\n", server.Key, word(server.Status), server.URL, server.Title)

		if server.Status == v1alpha1.ToolServerNotConnected || server.Status == v1alpha1.ToolServerExpired {
			waiting = append(waiting, server.Key)
		}
	}

	_ = table.Flush()

	if len(waiting) > 0 {
		text.WriteString("\nConnect your account with `aigw mcp connect " + waiting[0] + "`.\n")
	}

	for _, server := range list.Items {
		if server.Waiting != nil && *server.Waiting > 0 {
			_, _ = fmt.Fprintf(&text, "\n%d tools of %s wait for a review: `aigw mcp review %s`.\n", *server.Waiting, server.Key, server.Key)
		}
	}

	if len(list.Items) == 0 {
		text.Reset()
		text.WriteString("No MCP server is set up for you yet. An admin adds them to the gateway and says which groups may use them.")
	}

	if emitErr := support.Emit(cmd, list.Items, strings.TrimSuffix(text.String(), "\n")); emitErr != nil {
		return emitErr
	}

	return nil
}
