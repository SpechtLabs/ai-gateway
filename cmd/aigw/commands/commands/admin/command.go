// Package admin implements `aigw admin`, which serves the web UI and the
// usage API.
package admin

import (
	"github.com/spf13/cobra"

	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
)

// NewCommand returns the `aigw admin` command.
func NewCommand(options ...Option) *cobra.Command {
	cfg := newConfig(options...)

	return &cobra.Command{
		Use:     "admin",
		Short:   "Serve the web UI and the usage API",
		Example: "  aigw admin --config aigw.yaml",
		Args:    support.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if runErr := cfg.application.Admin(cmd.Context(), support.ConfigPath(cmd)); runErr != nil {
				return runErr
			}

			return nil
		},
	}
}
