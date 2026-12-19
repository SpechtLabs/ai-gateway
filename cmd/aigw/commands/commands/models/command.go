// Package models implements the `aigw models` subject.
//
//	command.go  the structural subject command
//	options.go  the collaborators shared by every verb
//	get.go      `aigw models get`
//	explain.go  `aigw models explain`
package models

import (
	"github.com/spf13/cobra"

	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
)

// NewCommand returns the `aigw models` subject.
func NewCommand(optionFunctions ...Option) *cobra.Command {
	opts := resolveOptions(optionFunctions)

	cmd := support.Structural(&cobra.Command{Use: "models", Short: "Look at the configured models"})
	cmd.AddCommand(newGetCommand(opts), newExplainCommand(opts))

	return cmd
}
