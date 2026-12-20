// Package dashboard implements the `aigw dashboard` subject, which writes
// the gateway's dashboard for the tool that shows it.
package dashboard

import (
	"fmt"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spf13/cobra"

	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
	"github.com/spechtlabs/ai-gateway/pkg/dashboard"
)

// NewCommand returns the `aigw dashboard` subject.
func NewCommand() *cobra.Command {
	cmd := support.Structural(&cobra.Command{
		Use:   "dashboard",
		Short: "Write the gateway's dashboard for Grafana",
	})

	cmd.AddCommand(support.Everyday(newGetCommand())...)

	return cmd
}

func newGetCommand() *cobra.Command {
	var format string

	cmd := &cobra.Command{
		Use:   "get",
		Short: "Print the dashboard, to import or to provision",
		Long: "Print the dashboard of the gateway. It belongs to this version of aigw: its panels ask for the\n" +
			"metrics this version exports. Import the result in Grafana, or provision it from a file.",
		Example: "  aigw dashboard get > aigw-gateway.json",
		Args:    support.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if format != "grafana" {
				return support.Usage(fmt.Sprintf("The dashboard format %q is unknown.", format), "Use `--format grafana`, the only one so far.")
			}

			content, writeErr := dashboard.Grafana(dashboard.Gateway())
			if writeErr != nil {
				return writeErr
			}

			if _, printErr := fmt.Fprint(cmd.OutOrStdout(), string(content)); printErr != nil {
				return humane.Wrap(printErr, "The output could not be written.", "Check that stdout is open.")
			}

			return nil
		},
	}

	_ = cmd.RegisterFlagCompletionFunc("format", cobra.FixedCompletions([]string{"grafana"}, cobra.ShellCompDirectiveNoFileComp))

	cmd.Flags().StringVar(&format, "format", "grafana", "tool the dashboard is for: grafana, the only one so far")

	return cmd
}
