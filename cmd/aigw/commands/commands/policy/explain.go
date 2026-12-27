package policy

import "github.com/spf13/cobra"

func newExplainCommand(opts *options) *cobra.Command {
	return newVerb(opts, &cobra.Command{
		Use:     "explain [flags] [paths]",
		Short:   "List the decisions a policy can make, each with its conditions",
		Example: "  aigw policy explain --policy gateway.models policies",
	})
}
