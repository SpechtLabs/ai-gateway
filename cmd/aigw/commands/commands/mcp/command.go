// Package mcp implements the `aigw mcp` subject: the MCP servers behind a
// gateway, and a person's own sign-ins there.
//
//	command.go     the structural subject command
//	options.go     the collaborators shared by every verb
//	get.go         `aigw mcp get`
//	connect.go     `aigw mcp connect`
//	disconnect.go  `aigw mcp disconnect`
//	headers.go     `aigw mcp headers`
//	review.go      `aigw mcp review`
//	approve.go     `aigw mcp approve`
//	revoke.go      `aigw mcp revoke`
//	calls.go       `aigw mcp calls`
//	switch.go      `aigw mcp switches`, `off`, `on`, `disable` and `enable`
//	sessions.go    `aigw mcp sessions`, `end` and `connections`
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
			"Administrators decide which tools of a server people get: `aigw mcp review`\n" +
			"shows what a server offers, and `aigw mcp approve` lets it through.\n\n" +
			"`aigw mcp calls` lists what was called, and what the gateway refused.\n\n" +
			"When something has to stop now, admins have four switches, from narrow to wide:\n" +
			"`aigw mcp end` for one session, `aigw mcp disconnect --user` for one person,\n" +
			"`aigw mcp disable` for one server, and `aigw mcp off` for everything. Each is in\n" +
			"effect on every replica within 2 seconds, and `aigw mcp switches` shows what\n" +
			"is switched off.\n\n" +
			"Sign in to the gateway with `aigw login` first.",
	})
	support.AddAddressFlag(cmd)
	cmd.AddCommand(support.Everyday(newGetCommand(opts), newConnectCommand(opts), newDisconnectCommand(opts), newHeadersCommand(opts),
		newProgramsCommand(opts), newForgetCommand(opts),
		newReviewCommand(opts), newApproveCommand(opts), newRevokeCommand(opts), newCallsCommand(opts),
		newSwitchesCommand(opts), newSessionsCommand(opts), newConnectionsCommand(opts), newEndCommand(opts), newDisableCommand(opts), newEnableCommand(opts),
		newOffCommand(opts), newOnCommand(opts), newManagedSettingsCommand(opts))...)

	return cmd
}
