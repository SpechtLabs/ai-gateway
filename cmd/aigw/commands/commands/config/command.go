// Package config implements the `aigw config` subject.
//
//	command.go   the structural subject command
//	options.go   the collaborators shared by every verb
//	validate.go  `aigw config validate`
//	resolve.go   `aigw config resolve`
//	bundle.go    `aigw config bundle`
//	diff.go      `aigw config diff`
//	schema.go    `aigw config schema`
package config

import (
	"github.com/spf13/cobra"

	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
)

// NewCommand returns the `aigw config` subject.
func NewCommand(optionFunctions ...Option) *cobra.Command {
	opts := resolveOptions(optionFunctions)

	cmd := support.Structural(&cobra.Command{
		Use:   "config",
		Short: "Work with the configuration file",
		Long: "Check, complete and compare the configuration file of a gateway. None of\n" +
			"these commands needs a running gateway.\n\n" +
			"The file is the one `--config` names, or AIGW_CONFIG, or aigw.yaml in the\n" +
			"directory you are in.",
	})

	cmd.AddCommand(newValidateCommand(opts), newResolveCommand(opts), newBundleCommand(opts), newDiffCommand(opts), newSchemaCommand())

	return cmd
}
