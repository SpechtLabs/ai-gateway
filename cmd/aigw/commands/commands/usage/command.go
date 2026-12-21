// Package usage implements the `aigw usage` subject.
//
//	command.go  the structural subject command
//	options.go  the collaborators shared by every verb
//	get.go      `aigw usage get`
//	explain.go  `aigw usage explain`
//	refusals.go `aigw usage refusals`
//	import.go   `aigw usage import`
package usage

import (
	"github.com/spf13/cobra"

	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
)

// NewCommand returns the `aigw usage` subject.
func NewCommand(optionFunctions ...Option) *cobra.Command {
	opts := resolveOptions(optionFunctions)

	cmd := support.Structural(&cobra.Command{Use: "usage", Short: "Show usage and refused requests, explain one request, or import usage from a log"})
	cmd.AddCommand(newGetCommand(opts), newExplainCommand(opts), newRefusalsCommand(opts), newImportCommand(opts))

	return cmd
}
