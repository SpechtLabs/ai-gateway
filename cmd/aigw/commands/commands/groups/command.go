// Package groups implements the `aigw groups` subject.
//
//	command.go  the structural subject command
//	options.go  the collaborators shared by every verb
//	get.go      `aigw groups get`
package groups

import (
	"github.com/spf13/cobra"

	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
)

// NewCommand returns the `aigw groups` subject.
func NewCommand(optionFunctions ...Option) *cobra.Command {
	opts := resolveOptions(optionFunctions)

	cmd := support.Structural(&cobra.Command{Use: "groups", Short: "Show the groups a gateway's rules can name",
		Long: "Show the groups a gateway's rules can name: those the identity provider sent by\n" +
			"SCIM, and those from the tokens of people who signed in.\n\n" +
			"These commands talk to the gateway's admin API, as a viewer or an admin: sign\n" +
			"in with `aigw login` first.",
	})
	support.AddAddressFlag(cmd)
	cmd.AddCommand(support.Everyday(newGetCommand(opts))...)

	return cmd
}
