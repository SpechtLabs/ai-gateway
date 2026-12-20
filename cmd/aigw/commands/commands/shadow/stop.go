package shadow

import (
	"fmt"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spf13/cobra"

	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
)

func newStopCommand(opts *options) *cobra.Command {
	return &cobra.Command{
		Use:     "stop",
		Short:   "Stop the current run early",
		Example: "  aigw shadow stop",
		Args:    support.NoArgs,
		RunE:    func(cmd *cobra.Command, _ []string) error { return runStop(cmd, opts) },
	}
}

func runStop(cmd *cobra.Command, opts *options) error {
	client, clientErr := opts.client(cmd)
	if clientErr != nil {
		return clientErr
	}

	list, listErr := client.ShadowReports(cmd.Context())
	if listErr != nil {
		return listErr
	}

	if len(list.Items) == 0 || !time.Now().Before(list.Items[0].Run.EndsAt) {
		return humane.New("No shadow run is going.", "See earlier ones with `aigw shadow report`.")
	}

	run := list.Items[0].Run
	if stopErr := client.StopShadow(cmd.Context(), run.ID); stopErr != nil {
		return stopErr
	}

	if emitErr := support.Emit(cmd, run, fmt.Sprintf("Stopped %s.", run.ID)); emitErr != nil {
		return emitErr
	}

	return nil
}
