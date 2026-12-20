// Package dashboard implements the `aigw dashboard` subject, which writes
// the gateway's dashboard for the tool that shows it.
//
//	command.go  the subject
//	get.go      prints the dashboard
package dashboard

import (
	"github.com/spf13/cobra"

	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
)

// NewCommand returns the `aigw dashboard` subject. Its verbs share nothing,
// so it takes no options.
func NewCommand() *cobra.Command {
	cmd := support.Structural(&cobra.Command{
		Use:   "dashboard",
		Short: "Write the gateway's dashboard for Grafana",
	})

	cmd.AddCommand(support.Everyday(newGetCommand())...)

	return cmd
}
