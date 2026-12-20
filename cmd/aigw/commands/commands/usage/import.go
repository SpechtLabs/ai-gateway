package usage

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
)

func newImportCommand(opts *options) *cobra.Command {
	return &cobra.Command{
		Use:   "import",
		Short: "Charge requests that only a log remembers, read from stdin",
		Long: "Charge requests that only a log remembers, read from stdin.\n\n" +
			"While Redis is away, a replica keeps finished requests in memory and in its log.\n" +
			"If it dies before Redis returns, this command reads them from the log. Importing\n" +
			"the same log twice changes nothing.",
		Example: "  gcloud logging read 'jsonPayload.settlement:*' --format json | aigw usage import",
		Args:    support.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			settings, loadErr := opts.application.LoadConfig(cmd.Context(), support.ConfigPath(cmd))
			if loadErr != nil {
				return loadErr
			}

			imported, importErr := opts.application.ImportUsage(cmd.Context(), settings, cmd.InOrStdin())
			if importErr != nil {
				return importErr
			}

			if emitErr := support.Emit(cmd, map[string]int{"imported": imported}, fmt.Sprintf("Charged %d requests.", imported)); emitErr != nil {
				return emitErr
			}

			return nil
		},
	}
}
