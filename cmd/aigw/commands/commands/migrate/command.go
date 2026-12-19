// Package migrate implements `aigw migrate`, which brings the database up to
// date.
package migrate

import (
	"github.com/spf13/cobra"

	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
)

// NewCommand returns the `aigw migrate` command.
func NewCommand(options ...Option) *cobra.Command {
	cfg := newConfig(options...)

	return &cobra.Command{
		Use:   "migrate",
		Short: "Bring the database up to date, before a new version starts",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			settings, loadErr := cfg.application.LoadConfig(cmd.Context(), support.ConfigPath(cmd))
			if loadErr != nil {
				return loadErr
			}

			if migrateErr := cfg.application.Migrate(cmd.Context(), settings); migrateErr != nil {
				return migrateErr
			}

			if emitErr := support.Emit(cmd, map[string]bool{"migrated": true}, "The database is up to date."); emitErr != nil {
				return emitErr
			}

			return nil
		},
	}
}
