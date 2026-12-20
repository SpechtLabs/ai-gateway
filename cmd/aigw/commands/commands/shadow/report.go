package shadow

import (
	"fmt"
	"slices"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spf13/cobra"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
)

// reportConfig holds the flags.
type reportConfig struct {
	options    *options
	failOnDiff bool
	accepted   []string
}

func newReportCommand(opts *options) *cobra.Command {
	cfg := &reportConfig{options: opts}
	cmd := &cobra.Command{
		Use:     "report",
		Short:   "Show how the candidate of the latest run differed",
		Example: "  aigw shadow report\n  aigw shadow report --fail-on-diff --accept cost --output json",
		Args:    support.NoArgs,
		RunE:    func(cmd *cobra.Command, _ []string) error { return runReport(cmd, cfg) },
	}

	cmd.Flags().BoolVar(&cfg.failOnDiff, "fail-on-diff", false, "fail if there are differences, or if nothing was compared")
	cmd.Flags().StringSliceVar(&cfg.accepted, "accept", nil, "types of differences that are expected and don't count, such as cost")

	return cmd
}

func runReport(cmd *cobra.Command, cfg *reportConfig) error {
	client, clientErr := cfg.options.client(cmd)
	if clientErr != nil {
		return clientErr
	}

	list, listErr := client.ShadowReports(cmd.Context())
	if listErr != nil {
		return listErr
	}

	if len(list.Items) == 0 {
		return humane.New("There was no shadow run yet.", "Start one with `aigw shadow start`.")
	}

	report := list.Items[0]
	if emitErr := support.Emit(cmd, report, describe(report)); emitErr != nil {
		return emitErr
	}

	if cfg.failOnDiff {
		if judgeErr := judge(report, cfg.accepted); judgeErr != nil {
			return judgeErr
		}
	}

	return nil
}

// judge decides whether a rollout may go on. A run without comparisons
// proves nothing, and neither does one whose copies mostly failed.
func judge(report v1alpha1.ShadowReport, accepted []string) humane.Error {
	if report.Compared == 0 {
		return humane.New("Nothing was compared.", "Run longer, or with a larger `--sample`. Check that the candidate answers.")
	}

	if report.Failed > report.Compared {
		return humane.New(fmt.Sprintf("%d copies failed and only %d were compared.", report.Failed, report.Compared), "Check the log of the candidate.")
	}

	unexpected := int64(0)

	for _, difference := range report.Differences {
		if !slices.Contains(accepted, difference.Type) {
			unexpected += difference.Count
		}
	}

	if unexpected > 0 {
		return humane.New(fmt.Sprintf("%d differences were not expected.", unexpected), "Look at the example requests above, or accept a type with `--accept`.")
	}

	return nil
}

func describe(report v1alpha1.ShadowReport) string {
	lines := make([]string, 0, 1+len(report.Differences))
	lines = append(lines, fmt.Sprintf("%s (%s): %d compared, %d identical, %d dropped, %d failed",
		report.Run.ID, report.Run.Tag, report.Compared, report.Identical, report.Dropped, report.Failed))

	for _, difference := range report.Differences {
		lines = append(lines, fmt.Sprintf("%8d  %-8s  %s  e.g. %s", difference.Count, difference.Type, difference.Summary, strings.Join(difference.Examples, ", ")))
	}

	return strings.Join(lines, "\n")
}
