// Package version implements `aigw version`, which prints the build
// information of the binary.
package version

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
)

// NewCommand returns the `aigw version` command.
func NewCommand(options ...Option) *cobra.Command {
	cfg := newConfig(options...)

	return &cobra.Command{
		Use:     "version",
		Short:   "Show the version of aigw",
		Example: "  aigw version\n  aigw version --output json",
		Args:    support.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			build := cfg.application.Build()

			if emitErr := support.Emit(cmd, build, fmt.Sprintf("aigw %s (%s, %s)", build.Version, build.Commit, build.Date)); emitErr != nil {
				return emitErr
			}

			return nil
		},
	}
}
