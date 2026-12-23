// Package mcp implements the `aigw mcp` subject: the MCP servers behind a
// gateway, and a person's own sign-ins there.
//
//	command.go     the structural subject command
//	options.go     the collaborators shared by every verb
//	get.go         `aigw mcp get`
//	connect.go     `aigw mcp connect`
//	disconnect.go  `aigw mcp disconnect`
//	headers.go     `aigw mcp headers`
package mcp

import (
	"github.com/spf13/cobra"

	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
)

// NewCommand returns the `aigw mcp` subject.
func NewCommand(optionFunctions ...Option) *cobra.Command {
	opts := resolveOptions(optionFunctions)

	cmd := support.Structural(&cobra.Command{Use: "mcp", Short: "Use the MCP servers behind a gateway",
		Long: "Use the MCP servers behind a gateway: see which ones you can use, and connect\n" +
			"your own account where a server wants to know who you are.\n\n" +
			"Your coding agent reaches every server at the gateway, with your gateway\n" +
			"sign-in. A server that needs your own account there asks for it once: `aigw mcp\n" +
			"connect` opens its sign-in page, and the gateway keeps what the server hands\n" +
			"back, encrypted, for your requests alone.\n\n" +
			"Sign in to the gateway with `aigw login` first.",
	})
	support.AddAddressFlag(cmd)
	cmd.AddCommand(support.Everyday(newGetCommand(opts), newConnectCommand(opts), newDisconnectCommand(opts), newHeadersCommand(opts))...)

	return cmd
}
