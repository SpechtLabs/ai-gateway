// Package policy implements the `aigw policy` subject.
//
//	command.go  the structural subject command
//	options.go  the collaborators shared by every verb
//	sigil.go    runs the Sigil CLI with the gateway's kinds
//	check.go    `aigw policy check`
//	test.go     `aigw policy test`
//	eval.go     `aigw policy eval`
//	explain.go  `aigw policy explain`
//	pack.go     `aigw policy pack`
//
// All verbs but `pack` are those of the Sigil CLI, linked with the kinds
// and host functions of the gateway. A policy therefore behaves here
// exactly as it does in the server. One tree holds the policies of every
// kind, and each file says in its header which kind it is for.
package policy

import (
	"github.com/spf13/cobra"

	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
)

// NewCommand returns the `aigw policy` subject.
func NewCommand(optionFunctions ...Option) *cobra.Command {
	opts := resolveOptions(optionFunctions)

	cmd := support.Structural(&cobra.Command{
		Use:   "policy",
		Short: "Check, test, explain and pack Sigil policies",
	})

	cmd.AddCommand(newCheckCommand(opts), newTestCommand(opts), newEvalCommand(opts), newExplainCommand(opts), newPackCommand())

	return cmd
}
