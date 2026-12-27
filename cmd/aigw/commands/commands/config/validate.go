package config

import (
	"cmp"
	"fmt"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spf13/cobra"

	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
	"github.com/spechtlabs/ai-gateway/pkg/guard/policy/survey"
	"github.com/spechtlabs/ai-gateway/pkg/metering/catalog"
)

// validation is the machine-readable result.
type validation struct {
	File      string            `json:"file"`
	Models    int               `json:"models"`
	Upstreams int               `json:"upstreams"`
	Groups    []string          `json:"groups"`
	Warnings  []catalog.Warning `json:"warnings"`

	// Rules is what doesn't fit between the policies and the file.
	Rules survey.Report `json:"rules"`
}

func newValidateCommand(opts *options) *cobra.Command {
	var (
		online bool
		groups []string
	)

	cmd := &cobra.Command{
		Use:   "validate",
		Short: "Check the configuration file and its policies, and report every problem",
		Long: "Check the configuration file, and then whether the policies it names fit it: a rule\n" +
			"that names an upstream, a group, a budget or a way to sign in that the file doesn't\n" +
			"have, a name that stands for a model nobody lists, a model that no rule routes.\n" +
			"The rules of a policy can't be listed, so they are asked for every model, MCP server\n" +
			"and budget, for a person without groups and for one person in each group: the\n" +
			"groups the file names, the ones a rule tests with `\"name\" in user.groups`, and\n" +
			"those given with `--group`. A rule that depends on anything else, such as a\n" +
			"single user, is not covered.",
		Example: "  aigw config validate --config aigw.yaml\n  aigw config validate --group engineering --group sales\n  aigw config validate --online",
		Args:    support.NoArgs,
		RunE:    func(cmd *cobra.Command, _ []string) error { return runValidate(cmd, opts, online, groups) },
	}

	cmd.Flags().BoolVar(&online, "online", false, "also ask the providers whether every model exists and where it runs")
	cmd.Flags().StringSliceVar(&groups, "group", nil, "a group of people to ask the rules for, besides the ones the file and the rules name (repeatable)")

	return cmd
}

func runValidate(cmd *cobra.Command, opts *options, online bool, groups []string) error {
	path := support.ConfigPath(cmd)

	settings, loadErr := opts.application.LoadConfig(cmd.Context(), path)
	if loadErr != nil {
		return loadErr
	}

	policies, policyErr := opts.application.Policies(cmd.Context(), settings)
	if policyErr != nil {
		return policyErr
	}

	asked := survey.New(settings, policies, groups)
	result := validation{
		File: path, Models: len(settings.Models), Upstreams: len(settings.Upstreams), Groups: asked.Groups(),
		Rules: asked.Check(cmd.Context()),
	}
	blocking := 0

	if online {
		_, warnings, resolveErr := opts.application.ResolveCatalog(cmd.Context(), settings, false)
		if resolveErr != nil {
			return resolveErr
		}

		result.Warnings = warnings
	}

	lines := make([]string, 0, len(result.Warnings)+len(result.Rules.Problems)+len(result.Rules.Warnings)+3) //nolint:mnd // The three lines at the end.

	for _, warning := range result.Warnings {
		if warning.Blocking {
			blocking++
		}

		lines = append(lines, fmt.Sprintf("%s  %s: %s", warning.Upstream, warning.Model, warning.Message))
	}

	for _, problem := range result.Rules.Problems {
		lines = append(lines, "error    "+problem)
	}

	for _, warning := range result.Rules.Warnings {
		lines = append(lines, "warning  "+warning)
	}

	lines = append(lines, result.Rules.Note,
		"Groups the rules were asked for: "+cmp.Or(strings.Join(result.Groups, ", "), "none")+". Name the others with `--group`.")

	if len(result.Rules.Problems) == 0 && blocking == 0 {
		lines = append(lines, fmt.Sprintf("%s is valid: %s at %s.", result.File, counted(result.Models, "model"), counted(result.Upstreams, "upstream")))
	}

	if emitErr := support.Emit(cmd, result, strings.Join(lines, "\n")); emitErr != nil {
		return emitErr
	}

	if len(result.Rules.Problems) > 0 {
		return humane.New(fmt.Sprintf("The policies and %s disagree in %s.", result.File, counted(len(result.Rules.Problems), "place")),
			"Correct the rules or the configuration named above.", "Run `aigw policy check` on the policies for mistakes in a rule itself.")
	}

	if blocking > 0 {
		return humane.New(fmt.Sprintf("The providers disagree in %d places.", blocking), "Correct the models named above.")
	}

	return nil
}

// counted writes a number with its noun, such as "1 model" or "32 models".
func counted(number int, noun string) string {
	if number == 1 {
		return "1 " + noun
	}

	return fmt.Sprintf("%d %ss", number, noun)
}
