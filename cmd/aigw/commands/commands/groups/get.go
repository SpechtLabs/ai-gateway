package groups

import (
	"fmt"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
)

// none stands for a value a group doesn't have.
const none = "-"

func newGetCommand(opts *options) *cobra.Command {
	return &cobra.Command{
		Use:     "get [group]",
		Aliases: []string{"list", "ls", "show"},
		Short:   "List the groups rules can name, or show one with the people in it",
		Long: "List the groups rules can name, or show one with the people in it.\n\n" +
			"A group with the source `scim` was sent by the identity provider. One with the\n" +
			"source `token` is a group or role from the tokens of people who signed in, and\n" +
			"its members are the people whose last token had it.\n\n" +
			"USED BY names the places in the configuration that name the group. A group\n" +
			"that nothing uses gives nobody anything.\n\n" +
			"Name one group by its ID, by the ID the identity provider has for it, or by its\n" +
			"name.",
		Example: "  aigw groups list\n" +
			"  aigw groups show engineering\n" +
			"  aigw groups show 9f6c1b1e-52d0-4a6e-8d6a-0c2f6f0f6e11 --output json",
		Args: support.Args(0, 1, "the ID or the name of one group"),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 1 {
				return runShow(cmd, opts, args[0])
			}

			return runList(cmd, opts)
		},
	}
}

func runList(cmd *cobra.Command, opts *options) error {
	client, clientErr := opts.client(cmd)
	if clientErr != nil {
		return clientErr
	}

	list, listErr := client.Groups(cmd.Context())
	if listErr != nil {
		return listErr
	}

	var text strings.Builder

	table := tabwriter.NewWriter(&text, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(table, "ID\tNAME\tSOURCE\tMEMBERS\tUSED BY\tLAST SYNC")

	for _, group := range list.Items {
		_, _ = fmt.Fprintf(table, "%s\t%s\t%s\t%d\t%s\t%s\n", group.ID, group.Name, group.Source, group.Members, usedBy(group), when(group.LastSync))
	}

	_ = table.Flush()

	if len(list.Items) == 0 {
		text.Reset()
		text.WriteString("The gateway knows no group yet.")
	}

	if emitErr := support.Emit(cmd, list.Items, strings.TrimSuffix(text.String(), "\n")); emitErr != nil {
		return emitErr
	}

	return nil
}

func runShow(cmd *cobra.Command, opts *options, identifier string) error {
	client, clientErr := opts.client(cmd)
	if clientErr != nil {
		return clientErr
	}

	detail, groupErr := client.Group(cmd.Context(), identifier)
	if groupErr != nil {
		return groupErr
	}

	if emitErr := support.Emit(cmd, detail, describe(detail)); emitErr != nil {
		return emitErr
	}

	return nil
}

// describe writes one group and its people.
func describe(detail v1alpha1.GroupDetail) string {
	var text strings.Builder

	table := tabwriter.NewWriter(&text, 0, 0, 2, ' ', 0)

	for _, line := range [][2]string{
		{"ID", detail.ID}, {"Name", detail.Name}, {"External ID", detail.ExternalID}, {"Source", string(detail.Source)},
		{"Members", fmt.Sprint(detail.Members)}, {"Used by", usedBy(detail.Group)}, {"Last sync", when(detail.LastSync)},
	} {
		if line[1] != "" && line[1] != none {
			_, _ = fmt.Fprintf(table, "%s:\t%s\n", line[0], line[1])
		}
	}

	_ = table.Flush()

	if len(detail.UsedBy) == 0 {
		text.WriteString("\nNo rule names this group, so it gives nobody anything.\n")
	}

	if len(detail.People) == 0 {
		return strings.TrimSuffix(text.String(), "\n")
	}

	text.WriteString("\n")

	people := tabwriter.NewWriter(&text, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(people, "MEMBER\tNAME\tACTIVE")

	for _, member := range detail.People {
		active := "yes"
		if !member.Active {
			active = "no"
		}

		_, _ = fmt.Fprintf(people, "%s\t%s\t%s\n", member.ID, member.Name, active)
	}

	_ = people.Flush()

	if more := detail.Members - len(detail.People); more > 0 {
		_, _ = fmt.Fprintf(&text, "and %d more\n", more)
	}

	return strings.TrimSuffix(text.String(), "\n")
}

func usedBy(group v1alpha1.Group) string {
	if len(group.UsedBy) == 0 {
		return none
	}

	return strings.Join(group.UsedBy, ", ")
}

func when(moment *time.Time) string {
	if moment == nil || moment.IsZero() {
		return none
	}

	return moment.UTC().Format(time.RFC3339)
}
