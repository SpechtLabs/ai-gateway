package setup

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	humane "github.com/sierrasoftworks/humane-errors-go"
)

// The clients this package knows.
const (
	// ClientClaudeCode is Anthropic's Claude Code.
	ClientClaudeCode = "claude-code"

	// ClientCodex is OpenAI's Codex.
	ClientCodex = "codex"
)

// Clients lists the names in the order they are set up.
func Clients() []string {
	return []string{ClientClaudeCode, ClientCodex}
}

// Path returns the configuration file of a client. Both programs let a
// variable move their directory, and it wins here too.
func Path(client, home string, lookup func(string) (string, bool)) string {
	directory, variable, file := ".claude", "CLAUDE_CONFIG_DIR", "settings.json"
	if client == ClientCodex {
		directory, variable, file = ".codex", "CODEX_HOME", "config.toml"
	}

	if moved, set := lookup(variable); set && moved != "" {
		return filepath.Join(moved, file)
	}

	return filepath.Join(home, directory, file)
}

// Result says what happened to one file.
type Result struct {
	// Client is the program the file belongs to.
	Client string `json:"client"`

	// Path is the file.
	Path string `json:"path"`

	// Changed is false when the file already had everything.
	Changed bool `json:"changed"`

	// Backup is the copy of the file as it was, if there was one.
	Backup string `json:"backup,omitempty"`

	// Content is what the file holds now, or would hold after a dry run.
	Content string `json:"content,omitempty"`
}

// Update merges the plan into the file of one client. With dryRun it only
// reports what it would write. The file as it was is kept beside it with
// the ending `.bak`.
func Update(client, path string, plan Plan, dryRun bool) (Result, humane.Error) {
	result := Result{Client: client, Path: path}

	//nolint:gosec // The path is the client's own configuration file.
	existing, readErr := os.ReadFile(path)
	if readErr != nil && !errors.Is(readErr, fs.ErrNotExist) {
		return result, humane.Wrap(readErr, "The file "+path+" can't be read.", "Check its permissions.")
	}

	var written []byte

	if client == ClientCodex {
		written = Codex(existing, plan)
	} else {
		merged, mergeErr := ClaudeCode(existing, plan)
		if mergeErr != nil {
			return result, mergeErr
		}

		written = merged
	}

	result.Changed, result.Content = !bytes.Equal(existing, written), string(written)
	if dryRun || !result.Changed {
		return result, nil
	}

	if mkdirErr := os.MkdirAll(filepath.Dir(path), 0o700); mkdirErr != nil {
		return result, humane.Wrap(mkdirErr, "The directory of "+path+" can't be created.", "Check the permissions of your home directory.")
	}

	if len(existing) > 0 {
		result.Backup = path + ".bak"
		//nolint:gosec // The path is the client's own configuration file.
		if backupErr := os.WriteFile(result.Backup, existing, 0o600); backupErr != nil {
			return result, humane.Wrap(backupErr, "The copy "+result.Backup+" can't be written.", "Check the permissions of the directory.")
		}
	}

	// Write beside the file and rename, so that a program reading it never
	// sees half of it.
	temporary := path + ".aigw-new"
	if writeErr := os.WriteFile(temporary, written, 0o600); writeErr != nil {
		return result, humane.Wrap(writeErr, "The file "+path+" can't be written.", "Check the permissions of the directory.")
	}

	if renameErr := os.Rename(temporary, path); renameErr != nil {
		return result, humane.Wrap(renameErr, "The file "+path+" can't be replaced.", "Check the permissions of the directory.")
	}

	return result, nil
}
