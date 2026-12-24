package mcp

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spf13/cobra"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
)

// The programs `aigw mcp managed-settings` writes for.
const (
	managedClaudeCode = "claude-code"
	managedCopilot    = "copilot"
	managedCodex      = "codex"

	// entryAll is the name of the entry for all servers at once, and
	// entryPrefix is in front of the name of one server's entry. They are
	// what `aigw setup` writes.
	entryAll    = "aigw"
	entryPrefix = entryAll + "-"
)

// managed is what the command was asked for.
type managed struct {
	client  string
	gateway string
	provide bool
}

// claudeSettings are the keys of Claude Code's managed settings that
// decide which MCP servers load. GitHub Copilot reads the first.
// https://code.claude.com/docs/en/managed-mcp
type claudeSettings struct {
	Allowed  []allowedServer          `json:"allowedMcpServers"`
	Only     bool                     `json:"allowManagedMcpServersOnly,omitempty"`
	Provided map[string]managedServer `json:"managedMcpServers,omitempty"`
}

type allowedServer struct {
	URL string `json:"serverUrl"`
}

type managedServer struct {
	Type string `json:"type"`
	URL  string `json:"url"`
}

func newManagedSettingsCommand(opts *options) *cobra.Command {
	asked := managed{}

	cmd := &cobra.Command{
		Use:   "managed-settings",
		Short: "Print the settings that keep a coding agent to the gateway's MCP servers",
		Long: "Print the settings that keep a coding agent to the gateway's MCP servers, for\n" +
			"your device management to hand out. With them a person can't add an MCP\n" +
			"server that goes around the gateway.\n\n" +
			"  claude-code   keys for `managed-settings.json`: an allowlist with the\n" +
			"                gateway's address, which nobody can widen\n" +
			"  copilot       the allowlist for GitHub Copilot's `managed-settings.json`\n" +
			"  codex         an `mcp_servers` table for `requirements.toml`, with one\n" +
			"                entry per server, because Codex matches name and address.\n" +
			"                The names are those `aigw setup` writes\n\n" +
			"`--provide` adds the servers themselves for Claude Code, so that everybody\n" +
			"has them without `aigw setup`. Claude Code takes no command for the sign-in\n" +
			"there, so it needs `mcp.clients.signIn` and an https address.\n\n" +
			"The output is the file's content and nothing else. Merge it into the\n" +
			"settings you already hand out. Codex's list comes from the servers of the\n" +
			"gateway, so print it again after you add one.",
		Example: "  aigw mcp managed-settings --client claude-code\n" +
			"  aigw mcp managed-settings --client claude-code --provide\n" +
			"  aigw mcp managed-settings --client codex --gateway https://aigw.example.com",
		Args: support.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return runManaged(cmd, opts, asked) },
	}

	cmd.Flags().StringVar(&asked.client, "client", managedClaudeCode, "the program: claude-code, copilot or codex")
	cmd.Flags().StringVar(&asked.gateway, "gateway", "", "the gateway's address as the programs reach it, if not the one you signed in for")
	cmd.Flags().BoolVar(&asked.provide, "provide", false, "also give everybody the servers (claude-code)")

	return cmd
}

func runManaged(cmd *cobra.Command, opts *options, asked managed) error {
	if !slices.Contains([]string{managedClaudeCode, managedCopilot, managedCodex}, asked.client) {
		return humane.New(fmt.Sprintf("There are no managed settings for %q.", asked.client), "Use `--client claude-code`, `--client copilot` or `--client codex`.")
	}

	if asked.provide && asked.client != managedClaudeCode {
		return humane.New("Only Claude Code takes servers from its managed settings.", "Leave `--provide` out, or use `--client claude-code`.")
	}

	client, clientErr := opts.client(cmd)
	if clientErr != nil {
		return clientErr
	}

	if asked.gateway == "" {
		asked.gateway = client.Address()
	}

	asked.gateway = strings.TrimSuffix(asked.gateway, "/")

	var servers []v1alpha1.ControlledServer

	// The allowlist of Claude Code and Copilot is one pattern, and needs
	// no list of servers and no role.
	if asked.client == managedCodex || asked.provide {
		control, controlErr := client.ToolControl(cmd.Context())
		if controlErr != nil {
			return controlErr
		}

		servers = control.Servers
	}

	if asked.provide {
		if provideErr := providable(cmd, opts, asked); provideErr != nil {
			return provideErr
		}
	}

	text, textErr := managedText(asked, servers)
	if textErr != nil {
		return textErr
	}

	if _, writeErr := fmt.Fprint(cmd.OutOrStdout(), text); writeErr != nil {
		return humane.Wrap(writeErr, "The output could not be written.", "Check that stdout is open.")
	}

	return nil
}

// providable checks what Claude Code demands of a server in its managed
// settings: an https address, and a sign-in without a command.
func providable(cmd *cobra.Command, opts *options, asked managed) humane.Error {
	if !strings.HasPrefix(asked.gateway, "https://") {
		return humane.New("Claude Code takes only https addresses from its managed settings, and the gateway's is "+asked.gateway+".",
			"Pass the address people use with `--gateway`.", "Leave `--provide` out and let people run `aigw setup`.")
	}

	client, clientErr := opts.client(cmd)
	if clientErr != nil {
		return clientErr
	}

	grants, grantsErr := client.ClientGrants(cmd.Context(), "")
	if grantsErr != nil {
		return grantsErr
	}

	if !grants.Enabled {
		return humane.New("Programs can't sign in by themselves at this gateway, and Claude Code runs no command for a server from its managed settings.",
			"Turn on `mcp.clients.signIn`.", "Leave `--provide` out and let people run `aigw setup`.")
	}

	return nil
}

// managedText is the content of the file.
func managedText(asked managed, servers []v1alpha1.ControlledServer) (string, humane.Error) {
	slices.SortFunc(servers, func(left, right v1alpha1.ControlledServer) int { return strings.Compare(left.Key, right.Key) })

	if asked.client == managedCodex {
		return codexRequirements(asked.gateway, servers), nil
	}

	// The address of one server, and the one for all of them at once.
	settings := claudeSettings{Allowed: []allowedServer{{URL: asked.gateway + "/mcp/*"}, {URL: asked.gateway + "/mcp"}}, Only: asked.client == managedClaudeCode}

	if asked.provide {
		settings.Provided = make(map[string]managedServer, len(servers))
		for _, server := range servers {
			settings.Provided[entryPrefix+server.Key] = managedServer{Type: "http", URL: asked.gateway + "/mcp/" + server.Key}
		}
	}

	encoded, encodeErr := json.MarshalIndent(settings, "", "  ")
	if encodeErr != nil {
		return "", humane.Wrap(encodeErr, "The settings could not be written as JSON.", "Report this as a bug.")
	}

	return string(encoded) + "\n", nil
}

// codexRequirements is the table of approved servers for Codex. A server
// loads when its name and its address are both in it. A table without
// entries switches MCP off, which is what a gateway without servers means.
// https://learn.chatgpt.com/docs/enterprise/managed-configuration
func codexRequirements(gateway string, servers []v1alpha1.ControlledServer) string {
	var text strings.Builder

	text.WriteString("# The MCP servers of the gateway at " + gateway + ".\n# Codex loads no other server. Written by `aigw mcp managed-settings --client codex`.\n")

	if len(servers) == 0 {
		text.WriteString("[mcp_servers]\n")

		return text.String()
	}

	// All servers at once, under the name the guide gives that entry.
	_, _ = fmt.Fprintf(&text, "\n[mcp_servers.%s]\nidentity = { url = %q }\n", entryAll, gateway+"/mcp")

	for _, server := range servers {
		// Keys are lower-case letters, digits and hyphens, and an address
		// is quoted by Go the way TOML reads a basic string.
		_, _ = fmt.Fprintf(&text, "\n[mcp_servers.%s]\nidentity = { url = %q }\n", entryPrefix+server.Key, gateway+"/mcp/"+server.Key)
	}

	return text.String()
}
