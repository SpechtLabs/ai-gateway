package config

import (
	"fmt"
	"os"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spf13/cobra"

	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
	"github.com/spechtlabs/ai-gateway/internal/app"
	"github.com/spechtlabs/ai-gateway/pkg/config/lock"
	"github.com/spechtlabs/ai-gateway/pkg/config/remote"
	"github.com/spechtlabs/ai-gateway/pkg/metering/catalog"
)

// resolveConfig holds the flags.
type resolveConfig struct {
	options *options
	public  bool
	force   bool
}

// resolution is the machine-readable result.
type resolution struct {
	File     string            `json:"file"`
	Models   int               `json:"models"`
	Written  bool              `json:"written"`
	Warnings []catalog.Warning `json:"warnings"`
}

func newResolveCommand(opts *options) *cobra.Command {
	cfg := &resolveConfig{options: opts}
	cmd := &cobra.Command{
		Use:     "resolve",
		Short:   "Ask the providers for model strings, prices and sizes, and write the lock file",
		Example: "  aigw config resolve --config aigw.yaml\n  aigw config resolve --public",
		Long: "Ask the providers for model strings, prices and sizes, and write the lock file\n" +
			"next to the configuration.\n" +
			"Review and commit it: the running gateway uses nothing else.",
		Args: support.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return runResolve(cmd, cfg) },
	}

	cmd.Flags().BoolVar(&cfg.public, "public", false, "use public price lists only, without logging in to a provider")
	cmd.Flags().BoolVar(&cfg.force, "force", false, "write the file although something is missing")

	return cmd
}

func runResolve(cmd *cobra.Command, cfg *resolveConfig) error {
	path := support.ConfigPath(cmd)
	if remote.Is(path) {
		return humane.New("`resolve` works with a local file.", "Run it where the configuration is kept, and upload what `aigw config bundle` prints.")
	}

	settings, _, readErr := cfg.options.application.ReadConfig(cmd.Context(), path)
	if readErr != nil {
		return readErr
	}

	entries, warnings, resolveErr := cfg.options.application.ResolveCatalog(cmd.Context(), settings, cfg.public)
	if resolveErr != nil {
		return resolveErr
	}

	blocking := 0
	lines := make([]string, 0, len(warnings)+1)

	for _, warning := range warnings {
		mark := "warning"
		if warning.Blocking {
			mark = "problem"
			blocking++
		}

		lines = append(lines, fmt.Sprintf("%s  %s  %s: %s", mark, warning.Upstream, warning.Model, warning.Message))
	}

	result := resolution{File: lock.Path(path), Models: len(entries), Warnings: warnings, Written: blocking == 0 || cfg.force}
	if result.Written {
		if writeErr := writeLock(result.File, entries); writeErr != nil {
			return writeErr
		}

		lines = append(lines, fmt.Sprintf("Wrote %s with %d models.", result.File, result.Models))
	}

	if emitErr := support.Emit(cmd, result, strings.Join(lines, "\n")); emitErr != nil {
		return emitErr
	}

	if !result.Written {
		return humane.New(fmt.Sprintf("%d problems keep the lock file from being written.", blocking), "Set the missing values in the configuration, or use `--force`.")
	}

	return nil
}

func writeLock(path string, entries []catalog.Entry) humane.Error {
	content, encodeErr := app.NewLock(entries).Encode()
	if encodeErr != nil {
		return encodeErr
	}

	if writeErr := os.WriteFile(path, content, 0o644); writeErr != nil { //nolint:gosec // It holds no secret and belongs into git.
		return humane.Wrap(writeErr, fmt.Sprintf("The lock file %q can't be written.", path), "Check the permissions of its directory.")
	}

	return nil
}
