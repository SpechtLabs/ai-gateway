package mcp

import (
	"encoding/json"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spf13/cobra"

	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
)

func newHeadersCommand(opts *options) *cobra.Command {
	return &cobra.Command{
		Use:   "headers",
		Short: "Print the headers that sign a coding agent in to the gateway's MCP servers",
		Long: "Print the headers that sign a coding agent in to the gateway's MCP servers, as\n" +
			"one JSON object, for programs that run a command to get them. `aigw setup`\n" +
			"makes the coding agents run it that can.\n\n" +
			"The header carries the token of your gateway sign-in, as `aigw token` prints\n" +
			"it. aigw gets the next one by itself before it ends, so a program runs the\n" +
			"command whenever it connects and doesn't keep the output.\n\n" +
			"The output is a secret: it lets anyone act as you at the gateway until the\n" +
			"token ends.",
		Example: "  aigw mcp headers",
		Args:    support.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			store, storeErr := opts.sessions()
			if storeErr != nil {
				return storeErr
			}

			fresh, freshErr := store.Fresh(cmd.Context())
			if freshErr != nil {
				return freshErr
			}

			if encodeErr := json.NewEncoder(cmd.OutOrStdout()).Encode(map[string]string{"Authorization": "Bearer " + fresh}); encodeErr != nil {
				return humane.Wrap(encodeErr, "The output could not be written.", "Check that stdout is open.")
			}

			return nil
		},
	}
}
