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

	cmd := support.Structural(&cobra.Command{Use: "shadow", Short: "Compare a candidate with the live gateway on real requests"})
	support.AddAddressFlag(cmd)
	cmd.AddCommand(support.Everyday(newStartCommand(opts), newReportCommand(opts), newStopCommand(opts))...)

	return cmd
}
