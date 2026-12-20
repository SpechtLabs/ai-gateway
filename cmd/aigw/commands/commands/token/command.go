// Package token implements `aigw token`, which prints a fresh token for tools
// that run a command to get one.
package token

import (
	"time"

	"github.com/spf13/cobra"

	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
)

// printed is the machine-readable result.
type printed struct {
	Token     string     `json:"token"`
	ExpiresAt *time.Time `json:"expiresAt,omitempty"`
}

// NewCommand returns the `aigw token` command.
func NewCommand(options ...Option) *cobra.Command {
	cfg := newConfig(options...)

	return &cobra.Command{
		Use:   "token",
		Short: "Print a fresh token for the gateway",
		Long: "Print a token for the gateway, and nothing else, for programs that run a\n" +
			"command to get one. `aigw setup` makes Claude Code and Codex run it.\n\n" +
			"The token is the one of your sign-in. It lasts a few minutes, and aigw gets\n" +
			"the next one by itself when less than a minute is left, so run the command\n" +
			"each time you need a token and don't keep its output. With `--output json`\n" +
			"the answer also says when the token ends.\n\n" +
			"The token is a secret: it lets anyone act as you at the gateway until it ends.",
		Example: "  curl -H \"Authorization: Bearer $(aigw token)\" https://ai.example.com/v1/models\n" +
			"  aigw token --output json",
		Args: support.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			store, storeErr := cfg.sessions()
			if storeErr != nil {
				return storeErr
			}

			fresh, freshErr := store.Fresh(cmd.Context())
			if freshErr != nil {
				return freshErr
			}

			result := printed{Token: fresh}
			if expires := support.Identify(fresh).Expires; !expires.IsZero() {
				result.ExpiresAt = &expires
			}

			if emitErr := support.Emit(cmd, result, fresh); emitErr != nil {
				return emitErr
			}

			return nil
		},
	}
}
