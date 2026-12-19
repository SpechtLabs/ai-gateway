// Package logout implements `aigw logout`, which forgets the session.
package logout

import (
	"github.com/spf13/cobra"

	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
)

// NewCommand returns the `aigw logout` command.
func NewCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "logout",
		Short: "Remove the session from the keychain",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			store, storeErr := support.SessionStore()
			if storeErr != nil {
				return storeErr
			}

			if deleteErr := store.Delete(); deleteErr != nil {
				return deleteErr
			}

			if emitErr := support.Emit(cmd, map[string]bool{"signedIn": false}, "You are signed out."); emitErr != nil {
				return emitErr
			}

			return nil
		},
	}
}
