// Package all implements `aigw all`, which runs the inference API, the web
// UI and the background jobs in one process.
package all

import (
	"github.com/spf13/cobra"

	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
)

const flagMigrate = "migrate"

// NewCommand returns the `aigw all` command.
func NewCommand(options ...Option) *cobra.Command {
	cfg := newConfig(options...)

	command := &cobra.Command{
		Use:   "all",
		Short: "Run the whole gateway in one process, for a trial or a small team",
		Long: "Run what `aigw serve`, `aigw admin` and `aigw worker` run, in one process and\n" +
			"on one address, `server.listen`. The web UI is under `/ui/`, its API under\n" +
			"`/api/`, the sign-in under `/auth/`, and the inference API everywhere else.\n" +
			"`admin.listen` and `worker.listen` are not used.\n\n" +
			"This is for a trial or a small team. The three parts restart and scale\n" +
			"together, so a new version of the web UI interrupts inference, and every\n" +
			"further instance also runs the jobs. Run the three roles apart once that\n" +
			"matters.\n\n" +
			"The process has one login at Postgres, `store.postgres.username`, for the\n" +
			"jobs and for the web UI. With `--migrate` that login also brings the database\n" +
			"up to date before the process answers, as `aigw migrate` does, so it has to\n" +
			"own the tables. Two instances that start together don't both do it: the\n" +
			"second waits for the first.",
		Example: "  aigw all --config aigw.yaml --migrate",
		Args:    support.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			migrate, _ := cmd.Flags().GetBool(flagMigrate)

			if runErr := cfg.application.All(cmd.Context(), support.ConfigPath(cmd), migrate); runErr != nil {
				return runErr
			}

			return nil
		},
	}

	command.Flags().Bool(flagMigrate, false, "bring the database up to date before answering")

	return command
}
