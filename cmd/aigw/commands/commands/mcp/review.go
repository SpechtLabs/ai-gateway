package mcp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"text/tabwriter"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spf13/cobra"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
)

func newReviewCommand(opts *options) *cobra.Command {
	var check bool

	cmd := &cobra.Command{
		Use:   "review <server> [tool]",
		Short: "Show the tools an MCP server offers, and which are approved",
		Long: "Show the tools an MCP server offers, and which are approved.\n\n" +
			"People get the tools of a server that an administrator approved, word for word\n" +
			"as they were approved. A model reads a tool's description as an instruction, so\n" +
			"a server that changes one later could tell every coding agent what to do. The\n" +
			"gateway holds such a change back until somebody has read it.\n\n" +
			"  new       the server offers it, nobody approved it, nobody gets it\n" +
			"  changed   the server changed it; people still get the approved form\n" +
			"  gone      the server dropped it; people are still offered it, and calls fail\n" +
			"  approved  people get it as the server offers it\n" +
			"  revoked   somebody took the approval back\n\n" +
			"ACCESS is the server's own claim. A tool that doesn't say it only reads counts\n" +
			"as one that can delete.\n\n" +
			"With a tool's name, the command prints the whole definition, and for a changed\n" +
			"tool both forms. The gateway looks at every server every 15 minutes. `--check`\n" +
			"looks now, which needs the admin role.",
		Example: "  aigw mcp review github\n" +
			"  aigw mcp review github --check\n" +
			"  aigw mcp review github create_issue",
		Args: support.Args(1, 2, "the name of one server from `aigw mcp list`, and optionally one tool"),
		RunE: func(cmd *cobra.Command, args []string) error { return runReview(cmd, opts, args, check) },
	}
	cmd.Flags().BoolVar(&check, "check", false, "ask the server for its tools now")

	return cmd
}

func runReview(cmd *cobra.Command, opts *options, args []string, check bool) error {
	client, clientErr := opts.client(cmd)
	if clientErr != nil {
		return clientErr
	}

	read := client.ToolReview
	if check {
		read = client.CheckTools
	}

	review, readErr := read(cmd.Context(), args[0])
	if readErr != nil {
		return readErr
	}

	if len(args) == 1 {
		return support.Emit(cmd, review, overview(review))
	}

	for _, tool := range review.Tools {
		if tool.Name == args[1] {
			return support.Emit(cmd, tool, detail(tool))
		}
	}

	return humane.New(fmt.Sprintf("The server %s has no tool named %q.", args[0], args[1]),
		"List its tools with `aigw mcp review "+args[0]+"`.")
}

// access is what a definition says the tool does.
func access(definition *v1alpha1.ToolDefinition) string {
	switch {
	case definition == nil:
		return ""
	case definition.ReadOnly:
		return "reads"
	case definition.Destructive:
		return "can delete"
	default:
		return "writes"
	}
}

// shownDefinition is the form of a tool a reviewer decides about: what
// the server offers, or what is approved once the server dropped it.
func shownDefinition(tool v1alpha1.ReviewedTool) *v1alpha1.ToolDefinition {
	if tool.Offered != nil {
		return tool.Offered
	}

	return tool.Approved
}

func overview(review v1alpha1.ToolReview) string {
	var text strings.Builder

	text.WriteString(looked(review))

	if len(review.Tools) > 0 {
		text.WriteString("\n")

		table := tabwriter.NewWriter(&text, 0, 0, 2, ' ', 0)
		_, _ = fmt.Fprintln(table, "TOOL\tSTATE\tACCESS\tHASH\tNOTE")

		for _, tool := range review.Tools {
			definition := shownDefinition(tool)

			hash := ""
			if definition != nil {
				hash = definition.Hash
			}

			_, _ = fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%s\n", tool.Name, tool.State, access(definition), hash, note(tool))
		}

		_ = table.Flush()
	}

	// The last column is often empty, and the table pads up to it.
	rows := strings.Split(text.String(), "\n")
	for index, row := range rows {
		rows[index] = strings.TrimRight(row, " ")
	}

	text.Reset()
	text.WriteString(strings.Join(rows, "\n"))

	parts := []string{strings.TrimSpace(text.String())}

	for _, skipped := range review.Skipped {
		parts = append(parts, "Left out: "+skipped.Name+". "+skipped.Reason)
	}

	if review.Waiting > 0 {
		parts = append(parts, "Read what waits with `aigw mcp review "+review.Server+" <tool>`, then approve it with\n`aigw mcp approve "+review.Server+" <tool>`.")
	}

	return strings.Join(parts, "\n\n")
}

// looked says when the gateway last asked the server, and how that went.
func looked(review v1alpha1.ToolReview) string {
	switch {
	case review.CheckedAt == nil:
		return "The gateway hasn't asked " + review.Server + " for its tools yet. Run `aigw mcp review " + review.Server + " --check`.\n"
	case review.Problem != "":
		return "The gateway couldn't ask " + review.Server + " at " + review.CheckedAt.UTC().Format(time.RFC3339) + ": " + review.Problem + "\nBelow is what it knew before.\n"
	default:
		return fmt.Sprintf("%s: %d waiting, asked at %s.\n", review.Server, review.Waiting, review.CheckedAt.UTC().Format(time.RFC3339))
	}
}

func note(tool v1alpha1.ReviewedTool) string {
	notes := []string{}

	if tool.State == v1alpha1.ToolChanged && tool.Offered != nil && tool.Approved != nil && access(tool.Offered) != access(tool.Approved) {
		notes = append(notes, "was "+access(tool.Approved))
	}

	if len(tool.Warnings) > 0 {
		notes = append(notes, "see warning")
	}

	return strings.Join(notes, ", ")
}

func indented(definition *v1alpha1.ToolDefinition) string {
	var pretty bytes.Buffer

	if indentErr := json.Indent(&pretty, definition.Definition, "  ", "  "); indentErr != nil {
		return "  " + string(definition.Definition)
	}

	return "  " + pretty.String()
}

func detail(tool v1alpha1.ReviewedTool) string {
	var text strings.Builder

	text.WriteString(tool.Name + " is " + tool.State + ".\n")

	for _, warning := range tool.Warnings {
		text.WriteString("Warning: " + warning + "\n")
	}

	if tool.Approved != nil && (tool.Offered == nil || tool.Offered.Hash != tool.Approved.Hash) {
		text.WriteString("\nApproved, which is what people get (" + tool.Approved.Hash + ", " + access(tool.Approved) + "):\n" + indented(tool.Approved) + "\n")
	}

	if tool.Offered != nil {
		text.WriteString("\nOffered by the server (" + tool.Offered.Hash + ", " + access(tool.Offered) + "):\n" + indented(tool.Offered) + "\n")
	}

	return strings.TrimSuffix(text.String(), "\n")
}
