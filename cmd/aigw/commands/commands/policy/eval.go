package policy

import "github.com/spf13/cobra"

func newEvalCommand(opts *options) *cobra.Command {
	return newVerb(opts, &cobra.Command{
		Use:     "eval [flags] [paths]",
		Short:   "Evaluate a policy and show why it decided what it did",
		Example: "  aigw policy eval --policy gateway.request --input request.json policies/request",
	})
}
