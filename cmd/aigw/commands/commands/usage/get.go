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

// getConfig holds the flags.
type getConfig struct {
	query admin.UsageQuery
	since time.Duration
}

func newGetCommand() *cobra.Command {
	cfg := &getConfig{}
	cmd := &cobra.Command{
		Use:     "get [filter]",
		Short:   "Show what you used and what it cost",
		Example: "  aigw usage get --by day,model --since 168h\n  aigw usage get 'model contains \"opus\" && cost > 5' --by session",
		Args:    cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg.query.Filter = strings.Join(args, " ")

			return runGet(cmd, cfg)
		},
	}

	support.AddAddressFlag(cmd)
	cmd.Flags().StringVar(&cfg.query.GroupBy, "by", "model", "dimensions separated by commas: user, group, model, upstream, client, session, day, hour")
	cmd.Flags().DurationVar(&cfg.since, "since", 0, "how far to look back, 30 days if not set")
	cmd.Flags().BoolVar(&cfg.query.Everyone, "everyone", false, "count all users, for viewers and admins")

	return cmd
}

func runGet(cmd *cobra.Command, cfg *getConfig) error {
	client, clientErr := support.AdminClient(cmd)
	if clientErr != nil {
		return clientErr
	}

	if cfg.since > 0 {
		cfg.query.From = time.Now().Add(-cfg.since)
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
	var text strings.Builder

	table := tabwriter.NewWriter(&text, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(table, strings.ToUpper(strings.Join(summary.GroupBy, "\t"))+"\tREQUESTS\tERRORS\tCOST")

	for _, row := range summary.Items {
		for _, dimension := range summary.GroupBy {
			_, _ = fmt.Fprint(table, row.Key[dimension]+"\t")
		}

		_, _ = fmt.Fprintf(table, "%d\t%d\t$%.4f\n", row.Requests, row.Errors, float64(row.CostMicros)/microsPerDollar)
	}

	_ = table.Flush()

	return strings.TrimSuffix(text.String(), "\n")
}
