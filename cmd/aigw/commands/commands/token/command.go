// Package token implements `aigw token`, which prints a fresh token for tools
// that run a command to get one.
package token

import (
	"encoding/json"
	"fmt"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spf13/cobra"

	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
	"github.com/spechtlabs/ai-gateway/pkg/clients/setup"
)

// printed is the machine-readable result.
type printed struct {
	Token     string     `json:"token"`
	ExpiresAt *time.Time `json:"expiresAt,omitempty"`
}

// forOpenCode is what OpenCode reads from the command of an identity: the
// token and, in seconds since 1970, when it ends. OpenCode asks again half
// a minute before that, and by then this command has the next token.
type forOpenCode struct {
	Token     string `json:"token"`
	ExpiresAt int64  `json:"expires_at,omitempty"`
}

// NewCommand returns the `aigw token` command.
func NewCommand(options ...Option) *cobra.Command {
	cfg := newConfig(options...)
	helper := ""

	cmd := &cobra.Command{
		Use:   "token",
		Short: "Print a fresh token for the gateway",
		Long: "Print a token for the gateway, and nothing else, for programs that run a\n" +
			"command to get one. `aigw setup` makes the coding agents run it that can.\n\n" +
			"The token is the one of your sign-in. It lasts as long as your identity\n" +
			"provider says, often an hour, and aigw gets the next one by itself when less\n" +
			"than a minute is left, so run the command each time you need a token and\n" +
			"don't keep its output. With `--output json` the answer also says when the\n" +
			"token ends.\n\n" +
			"`--helper` prints the token in the form one program's setting for such a\n" +
			"command reads. `aigw setup` writes it where a program needs it.\n\n" +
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

			if helper != "" {
				return forHelper(cmd, helper, result)
			}

			if emitErr := support.Emit(cmd, result, fresh); emitErr != nil {
				return emitErr
			}

			return nil
		},
	}

	cmd.Flags().StringVar(&helper, "helper", "", "print the token the way a program's helper setting reads it: "+setup.OpenCodeHelper)
	_ = cmd.RegisterFlagCompletionFunc("helper", cobra.FixedCompletions([]string{setup.OpenCodeHelper}, cobra.ShellCompDirectiveNoFileComp))

	return cmd
}

// forHelper prints the token in the form a program reads.
func forHelper(cmd *cobra.Command, helper string, result printed) error { //nolint:golint-sl,nolintlint // RunE returns error.
	if helper != setup.OpenCodeHelper {
		return support.Usage(fmt.Sprintf("`aigw token` knows no helper form for %q.", helper), "Use `--helper "+setup.OpenCodeHelper+"`, or leave the flag away for the bare token.")
	}

	answer := forOpenCode{Token: result.Token}
	if result.ExpiresAt != nil {
		answer.ExpiresAt = result.ExpiresAt.Unix()
	}

	if encodeErr := json.NewEncoder(cmd.OutOrStdout()).Encode(answer); encodeErr != nil {
		return humane.Wrap(encodeErr, "The output could not be written.", "Check that stdout is open.")
	}

	return nil
}
