// Package shadow implements the `aigw shadow` subject.
//
//	command.go  the structural subject command
//	options.go  the collaborators shared by every verb
//	start.go    `aigw shadow start`
//	report.go   `aigw shadow report`
//	stop.go     `aigw shadow stop`
package shadow

import (
	"github.com/spf13/cobra"

	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
)

// NewCommand returns the `aigw shadow` subject.
func NewCommand(optionFunctions ...Option) *cobra.Command {
	opts := resolveOptions(optionFunctions)

	cmd := support.Structural(&cobra.Command{Use: "shadow", Short: "Compare a candidate with the live gateway on real requests",
		Long: "Try a new configuration or new policies on real requests before anyone depends\n" +
			"on them. The live gateway goes on answering; a copy of what it decided is\n" +
			"compared with what the candidate would have decided.\n\n" +
			"These commands talk to the gateway's admin API, as an admin: sign in with\n" +
			"`aigw login` first.",
	})
	support.AddAddressFlag(cmd)
	cmd.AddCommand(support.Everyday(newStartCommand(opts), newReportCommand(opts), newStopCommand(opts))...)

	return cmd
}
