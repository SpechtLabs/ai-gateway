package setup

import (
	"os"
	"path/filepath"

	humane "github.com/sierrasoftworks/humane-errors-go"
)

// claudeTools is the file Claude Code keeps its MCP servers in:
// `.claude.json` in the home directory, which Claude Code also writes
// itself. A server for every project is a member of `mcpServers` at the top
// of it, which Claude Code calls the user scope.
//
// The format is in https://code.claude.com/docs/en/mcp: an entry with
// `type`, `url` and `headersHelper`, a command that Claude Code runs in a
// shell whenever it connects, and again after a 401, and that prints the
// headers as a JSON object. Only a helper of the user scope keeps the
// person's environment, which is why the entries go here and not into a
// project's `.mcp.json`.
type claudeTools struct{}

var _ Client = claudeTools{}

const (
	claudeStateTitle = "Claude Code's file .claude.json"

	// claudeServers is the member with the servers of the user scope.
	claudeServers = "mcpServers"

	// claudeServerHelper is the member with the command for the headers.
	claudeServerHelper = "headersHelper"
)

// ToolFile implements Tooled.
func (ClaudeCode) ToolFile() Client { return claudeTools{} }

// Name implements Client.
func (claudeTools) Name() string { return ClaudeCode{}.Name() }

// Title implements Client.
func (claudeTools) Title() string { return ClaudeCode{}.Title() }

// Path implements Client. With CLAUDE_CONFIG_DIR the file is in that
// directory, where a Claude Code from before `.claude.json` may have left a
// `.config.json` that it still prefers.
func (claudeTools) Path(home string, lookup Lookup) string {
	moved, set := lookup("CLAUDE_CONFIG_DIR")
	if !set || moved == "" {
		return filepath.Join(home, ".claude.json")
	}

	if info, statErr := os.Stat(filepath.Join(moved, ".config.json")); statErr == nil && !info.IsDir() {
		return filepath.Join(moved, ".config.json")
	}

	return filepath.Join(moved, ".claude.json")
}

// Apply implements Client. A run with nothing to write and nothing to take
// out returns the file as it is, so that no empty file appears.
func (claudeTools) Apply(existing []byte, plan Plan, before Record) ([]byte, Record, humane.Error) {
	wanted, gone, names := plan.tools(before)
	after := Record{Servers: names}

	if len(wanted) == 0 && len(gone) == 0 {
		return existing, after, nil
	}

	file, openErr := OpenJSON(existing, claudeStateTitle)
	if openErr != nil {
		return nil, before, openErr
	}

	for _, name := range gone {
		takeOut(file, 0, claudeServers, name)
	}

	for _, server := range wanted {
		file.Set("http", claudeServers, server.name, "type")
		file.Set(server.address, claudeServers, server.name, "url")
		file.Set(headersHelper(plan.Program), claudeServers, server.name, claudeServerHelper)
	}

	return file.Bytes(), after, nil
}

// Remove implements Client. An entry is the gateway's by its name and its
// helper, so it leaves with or without a Record.
func (claudeTools) Remove(existing []byte, before Record) ([]byte, humane.Error) {
	file, openErr := OpenJSON(existing, claudeStateTitle)
	if openErr != nil {
		return nil, openErr
	}

	names := ownServers(file, before, []string{claudeServers}, claudeServerHelper, ownHelper)
	if len(names) == 0 {
		return existing, nil
	}

	for _, name := range names {
		takeOut(file, 0, claudeServers, name)
	}

	return file.Bytes(), nil
}

// Check implements Client. The findings about Claude Code come from its
// settings file.
func (claudeTools) Check([]byte, Plan, Lookup) []Finding { return nil }
