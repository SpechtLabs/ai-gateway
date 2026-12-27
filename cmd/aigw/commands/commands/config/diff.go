package config

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
	"github.com/spechtlabs/ai-gateway/pkg/config/diff"
)

func newDiffCommand(opts *options) *cobra.Command {
	var (
		policies string
		groups   []string
	)

	cmd := &cobra.Command{
		Use:   "diff <old configuration>",
		Short: "Show who gains or loses models, and what runs elsewhere",
		Long: "Compare an older configuration and its policies with the current ones, and say\n" +
			"what changes in practice. Each configuration is read with the policies it names.\n" +
			"The rules of a policy can't be listed, so both sides are asked for a person without\n" +
			"groups and for one person in each group: the groups the configurations name, the\n" +
			"ones a rule tests with `\"name\" in user.groups`, and those given with `--group`.\n" +
			"A change for a single user doesn't show.",
		Example: "  git show main:aigw.yaml > old.yaml && git show main:aigw.lock.yaml > old.lock.yaml\n  aigw config diff old.yaml\n" +
			"  aigw config diff old.yaml --old-policies old-policies --group engineering --group sales",
		Args: support.Args(1, 1, "the older configuration file"),
		RunE: func(cmd *cobra.Command, args []string) error { return runDiff(cmd, opts, args[0], policies, groups) },
	}

	cmd.Flags().StringVar(&policies, "old-policies", "", "directory or zip file with the older policies, if not the ones the older configuration names")
	cmd.Flags().StringSliceVar(&groups, "group", nil, "a group of people to compare for, besides the ones the configurations and the rules name (repeatable)")

	return cmd
}

func runDiff(cmd *cobra.Command, opts *options, old, oldPolicies string, groups []string) error {
	before, beforeErr := opts.application.LoadConfig(cmd.Context(), old)
	if beforeErr != nil {
		return beforeErr
	}

	if oldPolicies != "" {
		before.Policies = oldPolicies
	}

	after, afterErr := opts.application.LoadConfig(cmd.Context(), support.ConfigPath(cmd))
	if afterErr != nil {
		return afterErr
	}

	older, olderErr := opts.application.Policies(cmd.Context(), before)
	if olderErr != nil {
		return olderErr
	}

	newer, newerErr := opts.application.Policies(cmd.Context(), after)
	if newerErr != nil {
		return newerErr
	}

	changes := diff.Compare(cmd.Context(), diff.Side{Settings: before, Policies: older}, diff.Side{Settings: after, Policies: newer}, groups)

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
