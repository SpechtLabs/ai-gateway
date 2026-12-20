// Package migrate implements `aigw migrate`, which brings the database up to
// date, and `aigw migrate status`, which says how far it is.
package migrate

import (
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
	"github.com/spechtlabs/ai-gateway/pkg/store/postgres/schema"
)

const flagDryRun = "dry-run"

// NewCommand returns the `aigw migrate` command.
func NewCommand(options ...Option) *cobra.Command {
	cfg := newConfig(options...)

	command := &cobra.Command{
		Use:   "migrate",
		Short: "Bring the database up to date, before a new version starts",
		Long: `Bring the database up to date, before a new version starts.

Every change keeps the version that runs now working, so run this first and
roll out the new version afterwards. It is safe to run twice, and to run again
after it was interrupted: it goes on where it stopped.

On a large database an index can take hours to build. The command waits for
it, and requests are answered in the meantime.`,
		Example: `  aigw migrate --config aigw.yaml
  aigw migrate --dry-run
  aigw migrate status --output json`,
		Args: support.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			settings, loadErr := cfg.application.LoadConfig(cmd.Context(), support.ConfigPath(cmd))
			if loadErr != nil {
				return loadErr
			}

			if dryRun, _ := cmd.Flags().GetBool(flagDryRun); dryRun {
				status, statusErr := cfg.application.SchemaStatus(cmd.Context(), settings)
				if statusErr != nil {
					return statusErr
				}

				return emit(cmd, status)
			}

			migrateErr := cfg.application.Migrate(cmd.Context(), settings, func(message string) { support.Note(cmd, message) })
			if migrateErr != nil {
				return migrateErr
			}

			return support.Emit(cmd, map[string]bool{"migrated": true}, "The database is up to date.")
		},
	}

	command.Flags().BoolP(flagDryRun, "n", false, "say what would change, and change nothing")
	command.AddCommand(newStatus(cfg))

	return command
}

func newStatus(cfg *config) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show which changes the database has, and which it still needs",
		Example: `  aigw migrate status
  aigw migrate status --output json`,
		Args: support.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			settings, loadErr := cfg.application.LoadConfig(cmd.Context(), support.ConfigPath(cmd))
			if loadErr != nil {
				return loadErr
			}

			status, statusErr := cfg.application.SchemaStatus(cmd.Context(), settings)
			if statusErr != nil {
				return statusErr
			}

			return emit(cmd, status)
		},
	}
}

// report is what `--output json` prints.
type report struct {
	// Version is the newest change the database has.
	Version int `json:"version"`

	// Needed is the newest change this binary knows.
	Needed int `json:"needed"`

	// UpToDate is set when this binary can run on the database.
	UpToDate bool `json:"upToDate"`

	// Applied are the changes that ran.
	Applied []applied `json:"applied"`

	// Pending are the names of the changes `aigw migrate` would run.
	Pending []string `json:"pending"`

	// Newer are the names of changes a later version of the program ran.
	Newer []string `json:"newer"`

	// Indexes are the indexes that are still being built.
	Indexes []schema.IndexProgress `json:"indexes"`
}

type applied struct {
	Name           string    `json:"name"`
	AppliedAt      time.Time `json:"appliedAt"`
	DurationMillis int64     `json:"durationMillis"`
	Binary         string    `json:"binary"`
}

func emit(cmd *cobra.Command, status schema.Status) error {
	found := report{
		Version: status.Version, Needed: status.Needed, UpToDate: len(status.Pending) == 0,
		Applied: []applied{}, Pending: []string{}, Newer: []string{}, Indexes: status.Indexes,
	}

	if found.Indexes == nil {
		found.Indexes = []schema.IndexProgress{}
	}

	var text strings.Builder

	for _, ran := range status.Applied {
		found.Applied = append(found.Applied, applied{Name: ran.Name, AppliedAt: ran.AppliedAt, DurationMillis: ran.Duration.Milliseconds(), Binary: ran.Binary})

		fmt.Fprintf(&text, "applied  %s  %s, took %s, by version %s\n", ran.Name,
			ran.AppliedAt.UTC().Format("2006-01-02 15:04"), ran.Duration.Round(time.Millisecond), ran.Binary)
	}

	for _, next := range status.Pending {
		found.Pending = append(found.Pending, next.Name)

		fmt.Fprintf(&text, "pending  %s\n", next.Name)
	}

	for _, later := range status.Newer {
		found.Newer = append(found.Newer, later.Name)
	}

	for _, index := range status.Indexes {
		fmt.Fprintf(&text, "building %s on %s, %d of %d partitions\n", index.Name, index.Table, index.Built, index.Partitions)
	}

	text.WriteString(summary(status))

	return support.Emit(cmd, found, text.String())
}

func summary(status schema.Status) string {
	switch {
	case len(status.Pending) > 0:
		return fmt.Sprintf("\nThe database has version %d, and this binary needs version %d. Run `aigw migrate`.", status.Version, status.Needed)
	case len(status.Newer) > 0:
		return fmt.Sprintf("\nThe database has version %d, which is newer than this binary. That is fine during a rollout.", status.Version)
	case len(status.Indexes) > 0:
		return "\nThe database is up to date. Run `aigw migrate` to finish the indexes."
	default:
		return "\nThe database is up to date."
	}
}
