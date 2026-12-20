// Package worker implements `aigw worker`, which runs the background jobs.
package worker

import (
	"github.com/spf13/cobra"

	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
)

// NewCommand returns the `aigw worker` command.
func NewCommand(options ...Option) *cobra.Command {
	cfg := newConfig(options...)

	return &cobra.Command{
		Use:     "worker",
		Short:   "Run the background jobs",
		Example: "  aigw worker --config aigw.yaml",
		Args:    support.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if runErr := cfg.application.Worker(cmd.Context(), support.ConfigPath(cmd)); runErr != nil {
				return runErr
			}

			return nil
		},
	}
}
