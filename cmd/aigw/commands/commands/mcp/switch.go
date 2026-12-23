package mcp

import (
	"fmt"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
)

const reasonUsage = "why, in a sentence: people whose requests are refused are told it"

// needReason refuses a switch nobody explained.
func needReason(reason, example string) error {
	if strings.TrimSpace(reason) != "" {
		return nil
	}

	return support.Usage("`--reason` is missing.", "Say why in a sentence, such as `"+example+"`. People whose requests are refused are told it, and the audit log keeps it.")
}

func newSwitchesCommand(opts *options) *cobra.Command {
	return &cobra.Command{
		Use:   "switches",
		Short: "Show what is switched off about MCP",
		Long: "Show what is switched off about MCP: all of it, or single servers, with who\n" +
			"switched it and why, and how many people have a sign-in at each server. Needs\n" +
			"the viewer role.",
		Example: "  aigw mcp switches",
		Args:    support.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, clientErr := opts.client(cmd)
			if clientErr != nil {
				return clientErr
			}

			control, readErr := client.ToolControl(cmd.Context())
			if readErr != nil {
				return readErr
			}

			return support.Emit(cmd, control, switched(control, ""))
		},
	}
}

func newOffCommand(opts *options) *cobra.Command {
	var reason string

	cmd := &cobra.Command{
		Use:   "off",
		Short: "Switch MCP off for everyone",
		Long: "Switch MCP off for everyone.\n\n" +
			"Within 2 seconds every replica refuses every MCP request and closes the ones\n" +
			"that are under way. Coding agents keep working: models are not affected. People\n" +
			"are told the reason you give, and nobody loses a sign-in, so `aigw mcp on` puts\n" +
			"everything back as it was. The audit log names you. Needs the admin role.\n\n" +
			"To stop less, use `aigw mcp disable` for one server, `aigw mcp disconnect\n" +
			"--user` for one person, or `aigw mcp end` for one session.",
		Example: "  aigw mcp off --reason \"Incident 42: a token leaked. Back within the hour.\"",
		Args:    support.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if reasonErr := needReason(reason, "--reason \"Incident 42\""); reasonErr != nil {
				return reasonErr
			}

			client, clientErr := opts.client(cmd)
			if clientErr != nil {
				return clientErr
			}

			control, switchErr := client.SwitchTools(cmd.Context(), true, reason)
			if switchErr != nil {
				return switchErr
			}

			return support.Emit(cmd, control, "MCP is off. Every replica refuses MCP requests within 2 seconds and closes the open ones.\n`aigw mcp on` switches it on again.")
		},
	}

	cmd.Flags().StringVar(&reason, "reason", "", reasonUsage)

	return cmd
}

func newOnCommand(opts *options) *cobra.Command {
	return &cobra.Command{
		Use:   "on",
		Short: "Switch MCP on again",
		Long: "Switch MCP on again, after `aigw mcp off`.\n\n" +
			"People reach their servers again within 2 seconds, with the sign-ins they had.\n" +
			"A server that was switched off by itself stays off until `aigw mcp enable`.\n" +
			"Needs the admin role.",
		Example: "  aigw mcp on",
		Args:    support.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, clientErr := opts.client(cmd)
			if clientErr != nil {
				return clientErr
			}

			control, switchErr := client.SwitchTools(cmd.Context(), false, "")
			if switchErr != nil {
				return switchErr
			}

			return support.Emit(cmd, control, switched(control, "MCP is on."))
		},
	}
}

func newDisableCommand(opts *options) *cobra.Command {
	var order v1alpha1.ToolStopOrder

	cmd := &cobra.Command{
		Use:   "disable <server>",
		Short: "Switch one MCP server off for everyone",
		Long: "Switch one MCP server off for everyone.\n\n" +
			"Within 2 seconds every replica refuses requests to the server and closes the\n" +
			"ones that are under way. The other servers are not affected. People are told\n" +
			"the reason you give. The audit log names you. Needs the admin role.\n\n" +
			"With `--disconnect` the gateway also deletes the sign-in of everyone at the\n" +
			"server and asks it to stop accepting them. Use that when the tokens themselves\n" +
			"are in doubt. Everyone then has to connect again after `aigw mcp enable`.",
		Example: "  aigw mcp disable github --reason \"GitHub reported a breach\"\n" +
			"  aigw mcp disable github --disconnect --reason \"Rotating every token\"",
		Args: support.Args(1, 1, "the name of one server, from `aigw mcp list`"),
		RunE: func(cmd *cobra.Command, args []string) error {
			if reasonErr := needReason(order.Reason, "--reason \"The vendor reported a breach\""); reasonErr != nil {
				return reasonErr
			}

			client, clientErr := opts.client(cmd)
			if clientErr != nil {
				return clientErr
			}

			control, switchErr := client.DisableToolServer(cmd.Context(), args[0], order)
			if switchErr != nil {
				return switchErr
			}

			text := args[0] + " is off. Every replica refuses requests to it within 2 seconds and closes the open ones."
			if order.Disconnect {
				text += fmt.Sprintf("\nThe gateway deleted %s there.", counted(control.Disconnected, "sign-in"))
			}

			return support.Emit(cmd, control, text+"\n`aigw mcp enable "+args[0]+"` switches it on again.")
		},
	}

	cmd.Flags().StringVar(&order.Reason, "reason", "", reasonUsage)
	cmd.Flags().BoolVar(&order.Disconnect, "disconnect", false, "also delete everyone's sign-in at the server")

	return cmd
}

func newEnableCommand(opts *options) *cobra.Command {
	return &cobra.Command{
		Use:   "enable <server>",
		Short: "Switch one MCP server on again",
		Long: "Switch one MCP server on again, after `aigw mcp disable`.\n\n" +
			"People reach it again within 2 seconds. Whoever lost their sign-in to\n" +
			"`--disconnect` connects again with `aigw mcp connect`. Needs the admin role.",
		Example: "  aigw mcp enable github",
		Args:    support.Args(1, 1, "the name of one server, from `aigw mcp list`"),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, clientErr := opts.client(cmd)
			if clientErr != nil {
				return clientErr
			}

			control, switchErr := client.EnableToolServer(cmd.Context(), args[0])
			if switchErr != nil {
				return switchErr
			}

			text := args[0] + " is on."
			if control.Off != nil {
				text += " People still can't reach it: MCP as a whole is off until `aigw mcp on`."
			}

			return support.Emit(cmd, control, text)
		},
	}
}

// counted is a number with its noun.
func counted(count int, noun string) string {
	if count == 1 {
		return "1 " + noun
	}

	return fmt.Sprintf("%d %ss", count, noun)
}

// stopped says who pulled a switch, when and why.
func stopped(item *v1alpha1.ToolStop) string {
	text := "since " + item.At.UTC().Format("2006-01-02 15:04") + " UTC"
	if item.By != "" {
		text += ", by " + item.By
	}

	if item.Reason != "" {
		text += ": " + printable(item.Reason)
	}

	return text
}

// switched writes the switches for people, below a first line if there is
// one.
func switched(control v1alpha1.ToolControl, first string) string {
	var text strings.Builder

	switch {
	case control.Off != nil:
		text.WriteString("MCP is off for everyone, " + stopped(control.Off) + "\n")
	case first != "":
		text.WriteString(first + "\n")
	default:
		text.WriteString("MCP is on.\n")
	}

	if len(control.Servers) == 0 {
		return strings.TrimSuffix(text.String(), "\n")
	}

	var written strings.Builder

	table := tabwriter.NewWriter(&written, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(table, "\nSERVER\tSTATE\tSIGNED IN\tSWITCHED")

	for _, server := range control.Servers {
		standing, note := "on", ""
		if server.Disabled != nil {
			standing, note = "off", stopped(server.Disabled)
		}

		people := "-"
		if server.SignIn == "personal" {
			people = fmt.Sprintf("%d", server.Connected)
		}

		_, _ = fmt.Fprintf(table, "%s\t%s\t%s\t%s\n", server.Key, standing, people, note)
	}

	_ = table.Flush()

	for row := range strings.Lines(written.String()) {
		text.WriteString(strings.TrimRight(row, " \n") + "\n")
	}

	return strings.TrimSuffix(text.String(), "\n")
}
