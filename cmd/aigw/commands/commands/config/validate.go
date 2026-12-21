package config

import (
	"fmt"
	"slices"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spf13/cobra"

	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/metering/catalog"
)

// validation is the machine-readable result.
type validation struct {
	File      string            `json:"file"`
	Models    int               `json:"models"`
	Upstreams int               `json:"upstreams"`
	Groups    []string          `json:"groups"`
	Warnings  []catalog.Warning `json:"warnings"`

	// RuleWarnings are about the file alone. See config.Config.Warnings.
	RuleWarnings []string `json:"ruleWarnings,omitempty"`
}

func newValidateCommand(opts *options) *cobra.Command {
	online := false
	cmd := &cobra.Command{
		Use:     "validate",
		Short:   "Check the configuration file and report every problem",
		Example: "  aigw config validate --config aigw.yaml\n  aigw config validate --online",
		Args:    support.NoArgs,
		RunE:    func(cmd *cobra.Command, _ []string) error { return runValidate(cmd, opts, online) },
	}

	cmd.Flags().BoolVar(&online, "online", false, "also ask the providers whether every model exists and where it runs")

	return cmd
}

func runValidate(cmd *cobra.Command, opts *options, online bool) error {
	path := support.ConfigPath(cmd)

	settings, loadErr := opts.application.LoadConfig(cmd.Context(), path)
	if loadErr != nil {
		return loadErr
	}

	result := validation{File: path, Models: len(settings.Models), Upstreams: len(settings.Upstreams), Groups: groupsOf(settings), RuleWarnings: settings.Warnings()}
	blocking := 0

	if online {
		_, warnings, resolveErr := opts.application.ResolveCatalog(cmd.Context(), settings, false)
		if resolveErr != nil {
			return resolveErr
		}

		result.Warnings = warnings
	}

	lines := make([]string, 0, len(result.Warnings)+len(result.RuleWarnings)+2)

	for _, warning := range result.Warnings {
		if warning.Blocking {
			blocking++
		}

		lines = append(lines, fmt.Sprintf("%s  %s: %s", warning.Upstream, warning.Model, warning.Message))
	}

	for _, warning := range result.RuleWarnings {
		lines = append(lines, "warning  "+warning)
	}

	lines = append(lines, "Groups the rules use: "+strings.Join(result.Groups, ", ")+". Compare them with the app roles of your identity provider.",
		fmt.Sprintf("%s is valid: %s at %s.", result.File, counted(result.Models, "model"), counted(result.Upstreams, "upstream")))

	if emitErr := support.Emit(cmd, result, strings.Join(lines, "\n")); emitErr != nil {
		return emitErr
	}

	if blocking > 0 {
		return humane.New(fmt.Sprintf("The providers disagree in %d places.", blocking), "Correct the models named above.")
	}

	return nil
}

// groupsOf lists every group a rule names. One that nobody has grants
// nothing, so a typo only shows up here.
func groupsOf(settings *config.Config) []string {
	groups := slices.Concat(settings.Auth.AdminGroups, settings.Auth.ViewerGroups, settings.Auth.ContentReaders)

	for _, grant := range settings.ModelAccess.Grants {
		groups = append(groups, grant.Group)
	}

	for _, budget := range settings.Budgets {
		for _, limit := range budget.Limits {
			groups = append(groups, limit.Group)
		}
	}

	for _, route := range settings.Routes {
		groups = append(groups, route.Groups...)
	}

	for _, policy := range settings.DataPolicies {
		groups = append(groups, policy.Groups...)
	}

	slices.Sort(groups)

	return slices.DeleteFunc(slices.Compact(groups), func(group string) bool { return group == "" })
}

// counted writes a number with its noun, such as "1 model" or "32 models".
func counted(number int, noun string) string {
	if number == 1 {
		return "1 " + noun
	}

	return fmt.Sprintf("%d %ss", number, noun)
}
