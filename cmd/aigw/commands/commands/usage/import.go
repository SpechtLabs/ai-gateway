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
			"the same log twice changes nothing. Requests that ended more than a week ago are\n" +
			"left out, because Redis no longer knows which of them it has charged.",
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

			text := fmt.Sprintf("Charged %d requests. The ones that were charged before changed nothing.", imported.Charged)
			if imported.TooOld > 0 {
				text += fmt.Sprintf("\nLeft out %d that ended more than a week ago: nobody can tell anymore whether they are charged.", imported.TooOld)
			}

			if emitErr := support.Emit(cmd, imported, text); emitErr != nil {
				return emitErr
			}

			return nil
		},
	}
}
