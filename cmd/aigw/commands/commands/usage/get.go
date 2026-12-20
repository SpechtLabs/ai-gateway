package usage

import (
	"fmt"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
	"github.com/spechtlabs/ai-gateway/pkg/client/admin"
)

const microsPerDollar = 1_000_000

// dimensions are what usage can be grouped by.
var dimensions = []string{"user", "group", "model", "upstream", "client", "session", "day", "hour"} //nolint:gochecknoglobals // An immutable table.

// getConfig holds the flags.
type getConfig struct {
	options *options
	query   admin.UsageQuery
	since   support.Span
}

func newGetCommand(opts *options) *cobra.Command {
	cfg := &getConfig{options: opts}
	cmd := &cobra.Command{
		Use:     "get [filter]",
		Aliases: []string{"list", "ls"},
		Short:   "Show what you used and what it cost",
		Long: "Show your requests and what they cost, for the last 30 days unless `--since`\n" +
			"says otherwise, summed up by model unless `--by` says otherwise.\n\n" +
			"A filter narrows it down, with the same words as the search of the web UI.\n" +
			"Put it in single quotes, so that the shell leaves it alone.\n\n" +
			"Viewers and admins see the usage of all people with `--everyone`.\n\n" +
			"`--output statusline` prints one short line for the status line of a coding\n" +
			"agent instead: what you spent of the budget that is closest to its limit, and\n" +
			"when it starts over. The answer is kept for three minutes, so a status line\n" +
			"may run it every second. It prints nothing, and doesn't fail, while you are\n" +
			"signed out or the gateway doesn't answer.",
		Example: "  aigw usage get\n" +
			"  aigw usage get --by day,model --since 7d\n" +
			"  aigw usage get 'model contains \"opus\" && cost > 5' --by session\n" +
			"  aigw usage get --everyone --by user --output json\n" +
			"  aigw usage get --output statusline",
		Args: cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if support.Output(cmd) == outputStatusLine {
				return runStatusLine(cmd, cfg.options)
			}

			cfg.query.Filter = strings.Join(args, " ")

			return runGet(cmd, cfg)
		},
	}

	support.AddAddressFlag(cmd)
	support.AddOutputFormats(cmd, outputStatusLine)
	cmd.Flags().StringVar(&cfg.query.GroupBy, "by", "model", "what to sum up by, separated by commas: "+strings.Join(dimensions, ", "))
	cmd.Flags().Var(&cfg.since, "since", "how far to look back, such as 36h, 7d or 2w (default 30d)")
	cmd.Flags().BoolVar(&cfg.query.Everyone, "everyone", false, "count all people, for viewers and admins")

	support.Everyday(cmd)

	_ = cmd.RegisterFlagCompletionFunc("by", cobra.FixedCompletions(dimensions, cobra.ShellCompDirectiveNoFileComp))

	return cmd
}

func runGet(cmd *cobra.Command, cfg *getConfig) error {
	client, clientErr := cfg.options.client(cmd)
	if clientErr != nil {
		return clientErr
	}

	if cfg.since > 0 {
		cfg.query.From = time.Now().Add(-time.Duration(cfg.since))
	}

	summary, usageErr := client.Usage(cmd.Context(), cfg.query)
	if usageErr != nil {
		return usageErr
	}

	if emitErr := support.Emit(cmd, summary, describe(summary)); emitErr != nil {
		return emitErr
	}

	return nil
}

func describe(summary v1alpha1.UsageSummary) string {
	if len(summary.Items) == 0 {
		return "No requests in this time. `--since` looks further back, and `--everyone` counts all people."
	}

	var text strings.Builder

	table := tabwriter.NewWriter(&text, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(table, strings.ToUpper(strings.Join(summary.GroupBy, "\t"))+"\tREQUESTS\tERRORS\tCOST")

	requests, failed, cost := int64(0), int64(0), int64(0)

	for _, row := range summary.Items {
		for _, dimension := range summary.GroupBy {
			_, _ = fmt.Fprint(table, row.Key[dimension]+"\t")
		}

		_, _ = fmt.Fprintf(table, "%d\t%d\t%s\n", row.Requests, row.Errors, dollars(row.CostMicros))

		requests, failed, cost = requests+row.Requests, failed+row.Errors, cost+row.CostMicros
	}

	if len(summary.Items) > 1 {
		_, _ = fmt.Fprintf(table, "TOTAL%s%d\t%d\t%s\n", strings.Repeat("\t", max(len(summary.GroupBy), 1)), requests, failed, dollars(cost))
	}

	_ = table.Flush()

	return strings.TrimSuffix(text.String(), "\n")
}

// dollars writes millionths of a dollar with four decimals, without a
// float on the way.
func dollars(micros int64) string {
	const perStep = microsPerDollar / 10_000

	rounded := (micros + perStep/2) / perStep

	return fmt.Sprintf("$%d.%04d", rounded/10_000, rounded%10_000)
}
