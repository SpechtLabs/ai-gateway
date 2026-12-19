package setup

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"
)

// Codex is OpenAI's Codex. It reads every model from the gateway and starts
// with the one the operator made its default, so its file names no model.
type Codex struct{}

var _ Client = Codex{}

// provider is the name of the gateway in Codex's file.
const provider = "aigw"

// Name implements Client.
func (Codex) Name() string { return "codex" }

// Title implements Client.
func (Codex) Title() string { return "Codex" }

// Path implements Client.
func (Codex) Path(home string, lookup Lookup) string {
	if moved, set := lookup("CODEX_HOME"); set && moved != "" {
		return filepath.Join(moved, "config.toml")
	}

	return filepath.Join(home, ".codex", "config.toml")
}

// Apply implements Client. The file is edited as text, so that comments and
// layout stay.
func (Codex) Apply(existing []byte, plan Plan, _ Record) ([]byte, Record, humane.Error) {
	root, rest := withoutGateway(existing, true)

	root = append(trimBlank(root), `model_provider = "`+provider+`"`)

	tables := []string{
		"[model_providers." + provider + "]",
		`name = "AI gateway"`,
		`base_url = ` + text(strings.TrimSuffix(plan.Gateway, "/")+"/v1"),
		`wire_api = "responses"`,
		"",
		"[model_providers." + provider + ".auth]",
		`command = ` + text(plan.Program),
		`args = ["token"]`,
		fmt.Sprintf("refresh_interval_ms = %d", tokenLifetime),
	}

	return join(root, rest, tables), Record{}, nil
}

// Remove implements Client. The gateway's tables are the gateway's by their
// name, so there is nothing to compare with the Record.
func (Codex) Remove(existing []byte, _ Record) ([]byte, humane.Error) {
	root, rest := withoutGateway(existing, false)

	return join(root, rest), nil
}

// withoutGateway splits the file into the lines before the first table and
// the tables, and leaves out what belongs to the gateway: its tables, and
// the line that selects it. With every, the line that selects any other
// provider goes too, because the caller writes a new one.
func withoutGateway(existing []byte, every bool) ([]string, []string) {
	var root, rest []string

	section, mine := "", false

	for line := range strings.SplitSeq(strings.TrimRight(string(existing), "\n"), "\n") {
		trimmed := strings.TrimSpace(line)

		if strings.HasPrefix(trimmed, "[") {
			section = strings.Trim(trimmed, "[] ")
			mine = section == "model_providers."+provider || strings.HasPrefix(section, "model_providers."+provider+".")
		}

		switch {
		case mine:
		case section == "" && key(trimmed) == "model_provider" && (every || selectsGateway(trimmed)):
		case section == "":
			root = append(root, line)
		default:
			rest = append(rest, line)
		}
	}

	return root, rest
}

// selectsGateway reports whether a `model_provider` line names the gateway.
func selectsGateway(line string) bool {
	_, value, _ := strings.Cut(line, "=")
	value, _, _ = strings.Cut(value, "#")

	return strings.Trim(strings.TrimSpace(value), `"'`) == provider
}

// join writes the parts with one blank line between them.
func join(parts ...[]string) []byte {
	var written []string

	for _, part := range parts {
		part = trimBlank(part)
		if len(part) == 0 {
			continue
		}

		if len(written) > 0 {
			written = append(written, "")
		}

		written = append(written, part...)
	}

	if len(written) == 0 {
		return nil
	}

	return []byte(strings.Join(written, "\n") + "\n")
}

// key returns the name a line of TOML sets, or nothing.
func key(line string) string {
	name, _, isPair := strings.Cut(line, "=")
	if !isPair || strings.HasPrefix(line, "#") {
		return ""
	}

	return strings.TrimSpace(name)
}

func trimBlank(lines []string) []string {
	for len(lines) > 0 && strings.TrimSpace(lines[0]) == "" {
		lines = lines[1:]
	}

	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}

	return lines
}

// text writes a TOML string. JSON's escapes are valid in TOML's basic
// strings.
func text(value string) string {
	encoded, _ := json.Marshal(value) //nolint:errchkjson // A string always has a JSON form.

	return string(encoded)
}
