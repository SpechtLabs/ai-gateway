package mcp

import (
	"fmt"
	"strings"
	"text/tabwriter"
	"time"
	"unicode"

	"github.com/spf13/cobra"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
	"github.com/spechtlabs/ai-gateway/pkg/client/admin"
)

const (
	// callsSince is how far `aigw mcp calls` looks back by default.
	callsSince = 24 * time.Hour

	// callsLimit is how many it shows by default.
	callsLimit = 50
)

// callsConfig holds the flags.
type callsConfig struct {
	since    support.Span
	user     string
	tool     string
	decision string
	session  string
	limit    int
}

func newCallsCommand(opts *options) *cobra.Command {
	cfg := &callsConfig{}
	cmd := &cobra.Command{
		Use:   "calls [server]",
		Short: "List the calls of MCP tools",
		Long: "List the calls of MCP tools that went through the gateway, the newest first:\n" +
			"who called which tool of which server, what the gateway decided, and how long\n" +
			"the call took. A call the gateway refused is listed too, with the reason.\n\n" +
			"The gateway decides one of four things. `allowed` went to the server as it\n" +
			"came. `flagged` went on, and a rule wanted it noted. `redacted` went on without\n" +
			"a secret that was in its arguments. `denied` never reached the server.\n\n" +
			"It covers the last day and shows 50 unless `--since` and `--limit` say otherwise.\n" +
			"Name a server to see only its calls.\n\n" +
			"You see your own. Viewers and admins see everybody's, or those of one person\n" +
			"with `--user`.\n\n" +
			"`--session` shows what one session did, with an ID from `aigw mcp sessions`.\n" +
			"Clients of the MCP revision 2026-07-28 have no sessions.\n\n" +
			"No line has the arguments or the result of a call: the gateway doesn't keep\n" +
			"them.",
		Example: "  aigw mcp calls\n" +
			"  aigw mcp calls github --decision denied --since 7d\n" +
			"  aigw mcp calls --user entra:0f6c2a --output json\n" +
			"  aigw mcp calls --session 3f9c1d2a-7b4e-4c1a-9e55-0d6f2b8a1c37",
		Args: support.Args(0, 1, "the name of one server at most"),
		RunE: func(cmd *cobra.Command, args []string) error { return runCalls(cmd, opts, cfg, args) },
	}

	cmd.Flags().Var(&cfg.since, "since", "how far to look back, such as 36h, 7d or 2w (default 1d)")
	cmd.Flags().StringVar(&cfg.user, "user", "", "the ID of one person, for viewers and admins")
	cmd.Flags().StringVar(&cfg.tool, "tool", "", "the exact name of one tool")
	cmd.Flags().StringVar(&cfg.decision, "decision", "", "only calls that were allowed, flagged, redacted or denied")
	cmd.Flags().StringVar(&cfg.session, "session", "", "the ID of one session, from the list of sessions")
	cmd.Flags().IntVar(&cfg.limit, "limit", callsLimit, "how many to show at most")

	return cmd
}

func runCalls(cmd *cobra.Command, opts *options, cfg *callsConfig, args []string) error {
	if cfg.limit < 1 {
		return support.Usage(fmt.Sprintf("`--limit` is %d, and nothing can be shown of that.", cfg.limit), "Use a number of 1 or more.")
	}

	client, clientErr := opts.client(cmd)
	if clientErr != nil {
		return clientErr
	}

	since := callsSince
	if cfg.since > 0 {
		since = time.Duration(cfg.since)
	}

	query := admin.ToolCallQuery{From: time.Now().Add(-since), User: cfg.user, Tool: cfg.tool, Decision: cfg.decision, Session: cfg.session, Limit: cfg.limit}
	if len(args) == 1 {
		query.Server = args[0]
	}

	list, more, listErr := client.ToolCalls(cmd.Context(), query)
	if listErr != nil {
		return listErr
	}

	return support.Emit(cmd, list, called(list, more))
}

// called writes a list of tool calls for people. more says that the limit
// left some out.
func called(list v1alpha1.ToolCallList, more bool) string {
	if len(list.Items) == 0 {
		return "No tool calls in this time. `--since` looks further back."
	}

	var written, text strings.Builder

	everyone := false
	for _, item := range list.Items {
		everyone = everyone || item.User != list.Items[0].User
	}

	table := tabwriter.NewWriter(&written, 0, 0, 2, ' ', 0)

	heading := "AT\t"
	if everyone {
		heading += "USER\t"
	}

	_, _ = fmt.Fprintln(table, heading+"SERVER\tTOOL\tDECISION\tTOOK\tWHY")

	for _, item := range list.Items {
		_, _ = fmt.Fprintf(table, "%s\t", item.At.UTC().Format("2006-01-02 15:04:05"))

		if everyone {
			_, _ = fmt.Fprintf(table, "%s\t", caller(item))
		}

		_, _ = fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%s\n", item.Server, printable(item.Tool), item.Decision, took(item), item.Why)
	}

	_ = table.Flush()

	// A call nothing objected to has no reason, and its line no padding.
	for row := range strings.Lines(written.String()) {
		text.WriteString(strings.TrimRight(row, " \n") + "\n")
	}

	if more {
		_, _ = fmt.Fprintf(&text, "\nThere are more than these %d. `--limit` shows more of them.\n", len(list.Items))
	}

	return strings.TrimSuffix(text.String(), "\n")
}

// caller is the name of whoever called, or their ID without one.
func caller(item v1alpha1.ToolCall) string {
	if item.UserName != "" {
		return item.UserName
	}

	return item.User
}

// took is the duration of a call that reached its server. A refused call
// took no time worth a number.
func took(item v1alpha1.ToolCall) string {
	if item.Decision == "denied" {
		return "-"
	}

	return (time.Duration(item.DurationMillis) * time.Millisecond).String()
}

// longestTool is how much of the name of a tool a line shows.
const longestTool = 64

// printable makes the name of a tool safe for a terminal. A client chooses
// the name of a tool it calls, so it may hold anything.
func printable(name string) string {
	shown := strings.Map(func(char rune) rune {
		if !unicode.IsPrint(char) {
			return '?'
		}

		return char
	}, name)

	if runes := []rune(shown); len(runes) > longestTool {
		return string(runes[:longestTool]) + "..."
	}

	return shown
}
