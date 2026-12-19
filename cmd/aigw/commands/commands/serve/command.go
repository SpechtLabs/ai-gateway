// Package serve implements `aigw serve`, which runs the inference API.
package serve

import (
	"github.com/spf13/cobra"

	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
)

// NewCommand returns the `aigw serve` command.
func NewCommand(options ...Option) *cobra.Command {
	cfg := newConfig(options...)

	return &cobra.Command{
		Use:   "serve",
		Short: "Run the inference API",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			settings, loadErr := cfg.application.LoadConfig(cmd.Context(), support.ConfigPath(cmd))
			if loadErr != nil {
				return loadErr
			}

			if runErr := cfg.application.Serve(cmd.Context(), settings); runErr != nil {
				return runErr
			}

			return nil
		},
	}
}
