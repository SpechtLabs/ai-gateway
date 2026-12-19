// Package config implements the `aigw config` subject.
//
//	command.go   the structural subject command
//	options.go   the collaborators shared by every verb
//	validate.go  `aigw config validate`
//	resolve.go   `aigw config resolve`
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
	})

	cmd.AddCommand(newValidateCommand(opts), newResolveCommand(opts), newDiffCommand(opts), newSchemaCommand())

	return cmd
}
