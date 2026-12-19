// Package token implements `aigw token`, which prints a fresh token for tools
// that run a command to get one.
package token

import (
	"github.com/spf13/cobra"

	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
)

// NewCommand returns the `aigw token` command.
func NewCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "token",
		Short: "Print a fresh token for the gateway",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			store, storeErr := support.SessionStore()
			if storeErr != nil {
				return storeErr
			}

			fresh, freshErr := store.Fresh(cmd.Context())
			if freshErr != nil {
				return freshErr
			}

			if emitErr := support.Emit(cmd, map[string]string{"token": fresh}, fresh); emitErr != nil {
				return emitErr
			}

			return nil
		},
	}
}
