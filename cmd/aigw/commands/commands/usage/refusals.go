package usage

import (
	"fmt"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
	"github.com/spechtlabs/ai-gateway/pkg/client/admin"
)

const (
	// refusalsSince is how far `aigw usage refusals` looks back by default.
	refusalsSince = 24 * time.Hour

	// refusalsLimit is how many it shows by default.
	refusalsLimit = 50
)

// refusalsConfig holds the flags.
type refusalsConfig struct {
	options *options
	since   support.Span
	user    string
	limit   int
}

func newRefusalsCommand(opts *options) *cobra.Command {
	cfg := &refusalsConfig{options: opts}
	cmd := &cobra.Command{
		Use:   "refusals",
		Short: "List the requests the gateway refused",
		Long: "List the requests the gateway refused before it called a provider, the newest\n" +
			"first, with the reason of each: a model you may not use, a budget that is used\n" +
			"up, a policy, a name the gateway doesn't know. Such a request has no usage, so\n" +
			"`aigw usage get` doesn't count it.\n\n" +
			"It covers the last day and shows 50 unless `--since` and `--limit` say otherwise.\n" +
			"`aigw usage explain <request ID>` says more about one of them.\n\n" +
			"You see your own. Viewers and admins see everybody's, or those of one person\n" +
			"with `--user`.\n\n" +
			"The gateway records the first six refusals of a person in a minute and counts\n" +
			"the rest. `+N` behind a reason and the last line say how many it left out. A\n" +
			"request without a valid token is never listed.",
		Example: "  aigw usage refusals\n" +
			"  aigw usage refusals --since 7d --limit 200\n" +
			"  aigw usage refusals --user entra:0f6c2a --output json",
		Args: support.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return runRefusals(cmd, cfg) },
	}

	support.AddAddressFlag(cmd)
	cmd.Flags().Var(&cfg.since, "since", "how far to look back, such as 36h, 7d or 2w (default 1d)")
	cmd.Flags().StringVar(&cfg.user, "user", "", "the ID of one person, for viewers and admins")
	cmd.Flags().IntVar(&cfg.limit, "limit", refusalsLimit, "how many to show at most")

	support.Everyday(cmd)

	return cmd
}

func runRefusals(cmd *cobra.Command, cfg *refusalsConfig) error {
	if cfg.limit < 1 {
		return support.Usage(fmt.Sprintf("`--limit` is %d, and nothing can be shown of that.", cfg.limit), "Use a number of 1 or more.")
	}

	client, clientErr := cfg.options.client(cmd)
	if clientErr != nil {
		return clientErr
	}

	since := refusalsSince
	if cfg.since > 0 {
		since = time.Duration(cfg.since)
	}

	list, more, listErr := client.Refusals(cmd.Context(), admin.RefusalQuery{From: time.Now().Add(-since), User: cfg.user, Limit: cfg.limit})
	if listErr != nil {
		return listErr
	}

	if emitErr := support.Emit(cmd, list, refused(list, more)); emitErr != nil {
		return emitErr
	}

	return nil
}

// refused writes a list of refused requests for people. more says that
// the limit left some out.
func refused(list v1alpha1.RefusedRequestList, more bool) string {
	if len(list.Items) == 0 {
		return "No refused requests in this time. `--since` looks further back."
	}

	var text strings.Builder

	everyone := false
	for _, item := range list.Items {
		everyone = everyone || item.User != list.Items[0].User
	}

	table := tabwriter.NewWriter(&text, 0, 0, 2, ' ', 0)

	heading := "AT\tREQUEST\t"
	if everyone {
		heading += "USER\t"
	}

	_, _ = fmt.Fprintln(table, heading+"MODEL\tSTATUS\tERROR\tREASON")

	for _, item := range list.Items {
		_, _ = fmt.Fprintf(table, "%s\t%s\t", item.At.UTC().Format("2006-01-02 15:04:05"), item.RequestID)

		if everyone {
			_, _ = fmt.Fprintf(table, "%s\t", person(item))
		}

		reason := item.Reason.Sentence
		if item.More > 0 {
			reason += fmt.Sprintf(" +%d", item.More)
		}

		_, _ = fmt.Fprintf(table, "%s\t%d\t%s\t%s\n", asked(item), item.Status, item.Error, reason)
	}

	_ = table.Flush()

	if more {
		_, _ = fmt.Fprintf(&text, "\nThere are more than these %d. `--limit` shows more of them.\n", len(list.Items))
	}

	if list.NotListed > 0 {
		_, _ = fmt.Fprintf(&text, "\n%d more were refused in this time and not recorded: the gateway keeps the first six of a person in a minute.\n", list.NotListed)
	}

	return strings.TrimSuffix(text.String(), "\n")
}

// person is the name of whoever sent a request, or their ID without one.
func person(item v1alpha1.RefusedRequest) string {
	if item.UserName != "" {
		return item.UserName
	}

	return item.User
}

// asked is the model of a request: the one behind the name where the
// gateway got that far, else the name the program sent.
func asked(item v1alpha1.RefusedRequest) string {
	if item.Model != "" {
		return item.Model
	}

	return item.RequestedModel
}
