package policy

import "github.com/spf13/cobra"

func newTestCommand(opts *options) *cobra.Command {
	return newVerb(opts, &cobra.Command{
		Use:     "test [flags] [paths]",
		Short:   "Run the test cases next to the policies",
		Example: "  aigw policy test policies",
	})
}
