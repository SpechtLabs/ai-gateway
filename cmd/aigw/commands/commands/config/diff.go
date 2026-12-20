package config

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
	"github.com/spechtlabs/ai-gateway/pkg/config/diff"
)

func newDiffCommand(opts *options) *cobra.Command {
	return &cobra.Command{
		Use:     "diff <old configuration>",
		Short:   "Show who gains or loses models, and what runs elsewhere",
		Example: "  git show main:aigw.yaml > old.yaml && git show main:aigw.lock.yaml > old.lock.yaml\n  aigw config diff old.yaml",
		Args:    support.Args(1, 1, "the older configuration file"),
		RunE:    func(cmd *cobra.Command, args []string) error { return runDiff(cmd, opts, args[0]) },
	}
}

func runDiff(cmd *cobra.Command, opts *options, old string) error {
	before, beforeErr := opts.application.LoadConfig(cmd.Context(), old)
	if beforeErr != nil {
		return beforeErr
	}

	after, afterErr := opts.application.LoadConfig(cmd.Context(), support.ConfigPath(cmd))
	if afterErr != nil {
		return afterErr
	}

	changes := diff.Compare(before, after)

	if emitErr := support.Emit(cmd, changes, describeChanges(changes)); emitErr != nil {
		return emitErr
	}

	return nil
}

func describeChanges(changes []diff.Change) string {
	if len(changes) == 0 {
		return "Nothing changes for anybody."
	}

	lines := make([]string, 0, len(changes))

	for _, change := range changes {
		if change.Kind != "access" {
			lines = append(lines, fmt.Sprintf("%-9s  %s: %s -> %s", change.Kind, change.Subject, orNothing(change.Before), orNothing(change.After)))

			continue
		}

		if change.After != "" {
			lines = append(lines, fmt.Sprintf("%-9s  %s gains %s", change.Kind, change.Subject, change.After))
		}

		if change.Before != "" {
			lines = append(lines, fmt.Sprintf("%-9s  %s loses %s", change.Kind, change.Subject, change.Before))
		}
	}

	return strings.Join(lines, "\n")
}

func orNothing(text string) string {
	if text == "" {
		return "nothing"
	}

	return text
}
