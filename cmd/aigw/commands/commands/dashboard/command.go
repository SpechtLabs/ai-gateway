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

	cmd.AddCommand(newGetCommand())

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
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if format != "grafana" {
				return humane.New("The format "+format+" is not known.", "Use --format grafana.")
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

	cmd.Flags().StringVar(&format, "format", "grafana", "The tool the dashboard is for. Only grafana so far")

	return cmd
}
