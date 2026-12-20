package models

import (
	"fmt"
	"strings"
	"text/tabwriter"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spf13/cobra"

	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
	"github.com/spechtlabs/ai-gateway/pkg/config/explain"
)

func newExplainCommand(opts *options) *cobra.Command {
	var upstream string

	cmd := &cobra.Command{
		Use:   "explain <model>",
		Short: "Show where every value of a model comes from",
		Long: "Show every value the gateway uses for a model, and where it comes from: the\n" +
			"configuration, the lock file, or a default. It reads the configuration file.",
		Example: "  aigw models explain gpt-5.6-sol --config aigw.yaml\n  aigw models explain gpt-5.6-sol --upstream foundry-se",
		Args:    support.Args(1, 1, "the name of a model"),
		ValidArgsFunction: func(cmd *cobra.Command, arguments []string, _ string) ([]string, cobra.ShellCompDirective) {
			return configured(cmd, opts, arguments), cobra.ShellCompDirectiveNoFileComp
		},
		RunE: func(cmd *cobra.Command, args []string) error { return runExplain(cmd, opts, args[0], upstream) },
	}

	cmd.Flags().StringVar(&upstream, "upstream", "", "only this upstream")

	return cmd
}

func runExplain(cmd *cobra.Command, opts *options, model, upstream string) error {
	path := support.ConfigPath(cmd)

	effective, loadErr := opts.application.LoadConfig(cmd.Context(), path)
	if loadErr != nil {
		return loadErr
	}

	// Completing a configuration changes it, so the written one is read
	// again.
	written, locked, readErr := opts.application.ReadConfig(cmd.Context(), path)
	if readErr != nil {
		return readErr
	}

	if alias, isAlias := effective.Aliases[model]; isAlias {
		model = alias.Model
	}

	described := explain.Explain(written, locked, effective, model, upstream)
	if len(described) == 0 {
		return humane.New(fmt.Sprintf("No upstream offers %q.", model), "Run `aigw models get --config "+path+"` for the list.")
	}

	var text strings.Builder

	for index, entry := range described {
		if index > 0 {
			text.WriteString("\n")
		}

		_, _ = fmt.Fprintf(&text, "%s at %s\n", entry.Model, entry.Upstream)

		table := tabwriter.NewWriter(&text, 0, 0, 2, ' ', 0)
		for _, value := range entry.Values {
			_, _ = fmt.Fprintf(table, "  %s\t%s\t%s\n", value.Name, value.Value, value.Origin)
		}

		_ = table.Flush()
	}

	if emitErr := support.Emit(cmd, described, strings.TrimSuffix(text.String(), "\n")); emitErr != nil {
		return emitErr
	}

	return nil
}
