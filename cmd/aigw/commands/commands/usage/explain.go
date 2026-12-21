package usage

import (
	"fmt"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
)

func newExplainCommand(opts *options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "explain <request ID>",
		Short: "Show why one request went where it went",
		Long: "Show what the gateway decided about one request: which model the name meant\n" +
			"and what let you use it, which providers could have run it and why each was\n" +
			"called, skipped or never needed, every call with what followed it, what the\n" +
			"gateway changed, and what the request took from your budgets.\n\n" +
			"The request ID is in the `X-Aigw-Request-Id` header of every answer and in the\n" +
			"web UI. You can look at your own requests. Viewers and admins can look at\n" +
			"everyone's.\n\n" +
			"A request from before the gateway kept its decisions shows its calls only.",
		Example: "  aigw usage explain 019b76da-a800-7a1a-8000-0000000000a1\n" +
			"  aigw usage explain 019b76da-a800-7a1a-8000-0000000000a1 --output json",
		Args: support.Args(1, 1, "the ID of one request"),
		RunE: func(cmd *cobra.Command, args []string) error { return runExplain(cmd, opts, args[0]) },
	}

	support.AddAddressFlag(cmd)
	support.Everyday(cmd)

	return cmd
}

func runExplain(cmd *cobra.Command, opts *options, request string) error {
	client, clientErr := opts.client(cmd)
	if clientErr != nil {
		return clientErr
	}

	decision, decisionErr := client.Decision(cmd.Context(), request)
	if decisionErr != nil {
		return decisionErr
	}

	if emitErr := support.Emit(cmd, decision, explained(decision)); emitErr != nil {
		return emitErr
	}

	return nil
}

// sentence returns what a reason says, or nothing without one.
func sentence(reason *v1alpha1.DecisionReason) string {
	if reason == nil {
		return ""
	}

	return reason.Sentence
}

// explained writes a decision for people, in the order things happened.
func explained(decision v1alpha1.Decision) string {
	var text strings.Builder

	head := tabwriter.NewWriter(&text, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintf(head, "Model:\t%s\n", decision.Model)

	if decision.RequestedModel != decision.Model {
		_, _ = fmt.Fprintf(head, "Asked for:\t%s\n", decision.RequestedModel)
	}

	for _, line := range [][2]string{{"Renamed", sentence(decision.Renamed)}, {"Allowed", sentence(decision.Allowed)}} {
		if line[1] != "" {
			_, _ = fmt.Fprintf(head, "%s:\t%s\n", line[0], line[1])
		}
	}

	_ = head.Flush()

	providers(&text, decision.Candidates)
	calls(&text, decision.Attempts)

	if len(decision.Changes) > 0 {
		text.WriteString("\nChanges:\n")
	}

	for _, change := range decision.Changes {
		_, _ = fmt.Fprintf(&text, "  %s\n", change.Sentence)
	}

	if len(decision.Budgets) > 0 {
		text.WriteString("\nBudgets:\n")

		budgets := tabwriter.NewWriter(&text, 0, 0, 2, ' ', 0)
		for _, budget := range decision.Budgets {
			_, _ = fmt.Fprintf(budgets, "  %s\theld back %s\tcharged %s\n", budget.Name, dollars(budget.ReservedMicros), dollars(budget.SettledMicros))
		}

		_ = budgets.Flush()
	}

	// A provider without a reason leaves spaces at the end of its line.
	lines := strings.Split(strings.TrimSuffix(text.String(), "\n"), "\n")
	for place, line := range lines {
		lines[place] = strings.TrimRight(line, " ")
	}

	return strings.Join(lines, "\n")
}

// providers writes the route: who was called, who was skipped and who was never needed.
func providers(text *strings.Builder, candidates []v1alpha1.DecisionCandidate) {
	if len(candidates) == 0 {
		text.WriteString("\nThe gateway kept no decisions for this request, only its calls.\n")

		return
	}

	text.WriteString("\nProviders, in the order of the route:\n")

	table := tabwriter.NewWriter(text, 0, 0, 2, ' ', 0)
	for _, candidate := range candidates {
		_, _ = fmt.Fprintf(table, "  %s\t%s\t%s\t%s\n", candidate.Upstream, candidate.Outcome, candidate.RunsAs, sentence(candidate.Reason))
	}

	_ = table.Flush()
}

// calls writes every call to a provider, with what the gateway did after it.
func calls(text *strings.Builder, attempts []v1alpha1.DecisionAttempt) {
	if len(attempts) > 0 {
		text.WriteString("\nCalls:\n")
	}

	for place, attempt := range attempts {
		_, _ = fmt.Fprintf(text, "  %d. %s\n", place+1, strings.Join(called(attempt), ", "))

		if next := sentence(attempt.Next); next != "" {
			_, _ = fmt.Fprintf(text, "     %s\n", next)
		}
	}
}

// called describes one call to a provider in the parts it has.
func called(attempt v1alpha1.DecisionAttempt) []string {
	parts := []string{attempt.Upstream}

	if attempt.ModelID != "" {
		parts[0] += " as " + attempt.ModelID
	}

	status := "no answer"
	if attempt.Status != 0 {
		status = fmt.Sprintf("status %d", attempt.Status)
	}

	if attempt.Error != "" {
		status += " (" + attempt.Error + ")"
	}

	parts = append(parts, status)

	if attempt.FirstByteMillis > 0 {
		parts = append(parts, "first byte after "+span(attempt.FirstByteMillis))
	}

	parts = append(parts, "done after "+span(attempt.DurationMillis))

	if attempt.ProviderRequestID != "" {
		parts = append(parts, "provider's ID "+attempt.ProviderRequestID)
	}

	return parts
}

func span(millis int64) string {
	return (time.Duration(millis) * time.Millisecond).String()
}
