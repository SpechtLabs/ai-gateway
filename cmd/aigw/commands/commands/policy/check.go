package policy

import "github.com/spf13/cobra"

func newCheckCommand(opts *options) *cobra.Command {
	return newVerb(opts, &cobra.Command{
		Use:     "check [flags] [paths]",
		Short:   "Type-check policies",
		Example: "  aigw policy check policies",
	})
}
