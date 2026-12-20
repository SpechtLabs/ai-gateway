// Package users implements the `aigw users` subject.
//
//	command.go  the structural subject command
//	options.go  the collaborators shared by every verb
//	get.go      `aigw users get`
package users

import (
	"github.com/spf13/cobra"

	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
)

// NewCommand returns the `aigw users` subject.
func NewCommand(optionFunctions ...Option) *cobra.Command {
	opts := resolveOptions(optionFunctions)

	cmd := support.Structural(&cobra.Command{Use: "users", Short: "Show the people a gateway knows",
		Long: "Show the people a gateway knows: those who sent a request, and those the\n" +
			"identity provider sent by SCIM before they did.\n\n" +
			"These commands talk to the gateway's admin API, as a viewer or an admin: sign\n" +
			"in with `aigw login` first.",
	})
	support.AddAddressFlag(cmd)
	cmd.AddCommand(support.Everyday(newGetCommand(opts))...)

	return cmd
}
