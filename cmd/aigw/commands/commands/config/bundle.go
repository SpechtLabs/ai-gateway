package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spf13/cobra"

	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
	"github.com/spechtlabs/ai-gateway/pkg/config/lock"
	"github.com/spechtlabs/ai-gateway/pkg/config/remote"
)

func newBundleCommand(opts *options) *cobra.Command {
	return &cobra.Command{
		Use:   "bundle",
		Short: "Print the configuration and its lock file as one file to deploy",
		Long: "Check the configuration, and print it together with the lock file next to it\n" +
			"as one file.\n\n" +
			"A gateway that reads its configuration from a bucket gets one object with one\n" +
			"generation, so the two can't come apart. Variables such as ${NAME} stay as\n" +
			"they are and are filled in where the gateway runs.",
		Example: "  aigw config bundle --config aigw.yaml > bundle.yaml\n" +
			"  gcloud storage cp bundle.yaml gs://example-config/aigw.yaml",
		Args: support.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return runBundle(cmd, opts) },
	}
}

func runBundle(cmd *cobra.Command, opts *options) error {
	path := support.ConfigPath(cmd)
	if remote.Is(path) {
		return humane.New("`bundle` works with a local file.", "Run it where the configuration is kept, and upload what it prints.")
	}

	if _, loadErr := opts.application.LoadConfig(cmd.Context(), path); loadErr != nil {
		return loadErr
	}

	content, readErr := os.ReadFile(path) //nolint:gosec // The operator chooses the file.
	if readErr != nil {
		return humane.Wrap(readErr, fmt.Sprintf("The configuration %q can't be read.", path), "Check its permissions.")
	}

	configuration, locked := lock.Split(content)
	if locked == nil {
		beside, lockErr := os.ReadFile(lock.Path(path))
		if lockErr != nil && !errors.Is(lockErr, fs.ErrNotExist) {
			return humane.Wrap(lockErr, fmt.Sprintf("The lock file %q can't be read.", lock.Path(path)), "Check its permissions.")
		}

		locked = beside
	}

	if _, writeErr := cmd.OutOrStdout().Write(lock.Bundle(configuration, locked)); writeErr != nil {
		return humane.Wrap(writeErr, "The output could not be written.", "Check that stdout is open.")
	}

	return nil
}
