// Package logout implements `aigw logout`, which forgets the session.
package logout

import (
	"strings"

	"github.com/spf13/cobra"

	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
	"github.com/spechtlabs/ai-gateway/pkg/clients/setup"
)

// NewCommand returns the `aigw logout` command.
func NewCommand(options ...Option) *cobra.Command {
	cfg := newConfig(options...)
	programs := strings.Join(setup.Titles(), " and ")

	return &cobra.Command{
		Use:   "logout",
		Short: "Sign out and remove the session from the keychain",
		Long: "Sign out on this machine: remove the session from the keychain of your\n" +
			"operating system. Your company account stays signed in in the browser.\n\n" +
			programs + " stay connected to the gateway and ask you to sign in\n" +
			"again. `aigw setup --remove` disconnects them.",
		Example: "  aigw logout\n  aigw logout && aigw setup --remove",
		Args:    support.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			store, storeErr := cfg.sessions()
			if storeErr != nil {
				return storeErr
			}

			if deleteErr := store.Delete(); deleteErr != nil {
				return deleteErr
			}

			text := "You are signed out.\n" +
				programs + " stay connected to the gateway. Run `aigw login` to use them again, or `aigw setup --remove` to disconnect them."

			if emitErr := support.Emit(cmd, map[string]bool{"signedIn": false}, text); emitErr != nil {
				return emitErr
			}

			return nil
		},
	}
}
