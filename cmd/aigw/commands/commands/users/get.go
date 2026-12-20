package users

import (
	"fmt"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
)

func newGetCommand(opts *options) *cobra.Command {
	search := ""

	cmd := &cobra.Command{
		Use:     "get [user]",
		Aliases: []string{"list", "ls", "show"},
		Short:   "List the people a gateway knows, or show one of them",
		Long: "List the people a gateway knows, or show one of them by ID.\n\n" +
			"The source says how the gateway came to know someone: `signIn` sent a request,\n" +
			"`scim` was sent by the identity provider and never sent a request, and `both`\n" +
			"did both. Someone who is not active was disabled or deleted at the identity\n" +
			"provider, and their requests are refused.",
		Example: "  aigw users list\n" +
			"  aigw users list --search example.com --output json\n" +
			"  aigw users show entra:5d2c1a0e-7b3f-4c8d-9e6a-1f0b2c3d4e5f",
		Args: support.Args(0, 1, "the ID of one user"),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 1 {
				return runShow(cmd, opts, args[0])
			}

			return runList(cmd, opts, search)
		},
	}

	cmd.Flags().StringVar(&search, "search", "", "list only people whose name, ID, user name, external ID or email has this in it")

	return cmd
}

func runList(cmd *cobra.Command, opts *options, search string) error {
	client, clientErr := opts.client(cmd)
	if clientErr != nil {
		return clientErr
	}

	users, usersErr := client.Users(cmd.Context(), search)
	if usersErr != nil {
		return usersErr
	}

	var text strings.Builder

	table := tabwriter.NewWriter(&text, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(table, "ID\tNAME\tSOURCE\tACTIVE\tBLOCKED\tSCIM GROUPS\tLAST SEEN")

	for _, user := range users {
		_, _ = fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%s\t%d\t%s\n", user.ID, user.Name, user.Source, yes(user.Active), yes(user.Blocked),
			len(user.ProvisionedGroups), when(user.LastSeen))
	}

	_ = table.Flush()

	if len(users) == 0 {
		text.Reset()
		text.WriteString("The gateway knows nobody yet.")

		if search != "" {
			text.Reset()
			text.WriteString("Nobody matches " + search + ".")
		}
	}

	if emitErr := support.Emit(cmd, users, strings.TrimSuffix(text.String(), "\n")); emitErr != nil {
		return emitErr
	}

	return nil
}

func runShow(cmd *cobra.Command, opts *options, identifier string) error {
	client, clientErr := opts.client(cmd)
	if clientErr != nil {
		return clientErr
	}

	user, userErr := client.User(cmd.Context(), identifier)
	if userErr != nil {
		return userErr
	}

	if emitErr := support.Emit(cmd, user, describe(user)); emitErr != nil {
		return emitErr
	}

	return nil
}

// describe writes one user for people. Lines without a value are left out.
func describe(user v1alpha1.User) string {
	provisioned := make([]string, 0, len(user.ProvisionedGroups))
	for _, group := range user.ProvisionedGroups {
		provisioned = append(provisioned, group.Name)
	}

	blocked := yes(user.Blocked)
	if user.BlockReason != "" {
		blocked += ", " + user.BlockReason
	}

	lines := [][2]string{
		{"ID", user.ID}, {"Name", user.Name}, {"Source", string(user.Source)}, {"Active", yes(user.Active)}, {"Blocked", blocked},
		{"User name", user.UserName}, {"External ID", user.ExternalID},
		{"Provisioned groups", strings.Join(provisioned, ", ")}, {"Groups of the last token", strings.Join(user.Groups, ", ")},
		{"First seen", when(user.FirstSeen)}, {"Last seen", when(user.LastSeen)}, {"Last sync", when(user.LastSync)},
	}

	var text strings.Builder

	table := tabwriter.NewWriter(&text, 0, 0, 2, ' ', 0)

	for _, line := range lines {
		if line[1] != "" && line[1] != never {
			_, _ = fmt.Fprintf(table, "%s:\t%s\n", line[0], line[1])
		}
	}

	_ = table.Flush()

	return strings.TrimSuffix(text.String(), "\n")
}

// never stands for a time that didn't come yet.
const never = "never"

func when(moment *time.Time) string {
	if moment == nil || moment.IsZero() {
		return never
	}

	return moment.UTC().Format(time.RFC3339)
}

func yes(value bool) string {
	if value {
		return "yes"
	}

	return "no"
}
