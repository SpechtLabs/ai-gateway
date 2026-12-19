// Package setup writes the gateway into the configuration files of coding
// agents: `~/.claude/settings.json` of Claude Code and `~/.codex/config.toml`
// of Codex.
//
// It only writes what can't be discovered: the gateway's address and how to
// get a token. Both programs then read the list of models from the gateway.
// Everything else in a file stays as it is.
package setup

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"
)

// Plan is what to write.
type Plan struct {
	// Gateway is the address for requests to models, without `/v1`.
	Gateway string

	// Program is the absolute path of `aigw`, which prints tokens.
	Program string

	// OtherModels are models that Claude Code's own discovery leaves out,
	// because their names don't contain `claude`. They are added to its
	// model picker by name.
	OtherModels []Model
}

// Model is an entry for a model picker.
type Model struct {
	// Name is what to send as `model`.
	Name string

	// Label is what people see.
	Label string

	// Description is one sentence.
	Description string
}

// document is a settings file of Claude Code. It is a map, because every
// key this package doesn't know has to stay.
type document map[string]any

// tokenLifetime is how long the programs keep a token before they ask for a
// new one, in milliseconds. `aigw token` renews one that has less than a
// minute left, so a kept token never expires in use.
const tokenLifetime = 50_000

// ClaudeCode merges the plan into Claude Code's settings.
func ClaudeCode(existing []byte, plan Plan) ([]byte, humane.Error) {
	settings := document{}

	if len(bytes.TrimSpace(existing)) > 0 {
		if decodeErr := json.Unmarshal(existing, &settings); decodeErr != nil {
			return nil, humane.Wrap(decodeErr, "Claude Code's settings file isn't valid JSON.", "Repair or remove the file, then run the command again.")
		}
	}

	environment, _ := settings["env"].(map[string]any)
	if environment == nil {
		environment = map[string]any{}
	}

	environment["ANTHROPIC_BASE_URL"] = strings.TrimSuffix(plan.Gateway, "/")
	environment["CLAUDE_CODE_API_KEY_HELPER_TTL_MS"] = fmt.Sprint(tokenLifetime)

	// Claude Code asks the gateway for its models only with this.
	environment["CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY"] = "1"

	settings["env"] = environment
	settings["apiKeyHelper"] = quote(plan.Program) + " token"

	pick(settings, plan.OtherModels)

	encoded, encodeErr := json.MarshalIndent(settings, "", "  ")
	if encodeErr != nil {
		return nil, humane.Wrap(encodeErr, "The settings can't be written as JSON.", "Report this as a bug.")
	}

	return append(encoded, '\n'), nil
}

// pick adds rows to Claude Code's model picker. A row for the same model
// is replaced, and every other row stays, the person's own included. The
// rows carry only fields Claude Code documents, because it drops a row it
// can't parse.
func pick(settings document, models []Model) {
	if len(models) == 0 {
		return
	}

	picker, _ := settings["modelPicker"].(map[string]any)
	if picker == nil {
		picker = map[string]any{}
	}

	current, _ := picker["options"].([]any)
	options := slices.DeleteFunc(slices.Clone(current), func(option any) bool {
		entry, _ := option.(map[string]any)

		return slices.ContainsFunc(models, func(model Model) bool { return entry["model"] == model.Name })
	})

	for _, model := range models {
		entry := map[string]any{"model": model.Name}
		if model.Label != "" {
			entry["label"] = model.Label
		}

		if model.Description != "" {
			entry["description"] = model.Description
		}

		options = append(options, entry)
	}

	picker["options"] = options
	settings["modelPicker"] = picker
}

// provider is the name of the gateway in Codex's file.
const provider = "aigw"

// Codex merges the plan into Codex's configuration. The file is edited as
// text, so that comments and layout stay.
func Codex(existing []byte, plan Plan) []byte {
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
		case section == "" && key(trimmed) == "model_provider":
		case section == "":
			root = append(root, line)
		default:
			rest = append(rest, line)
		}
	}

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

	parts := [][]string{trimBlank(root), trimBlank(rest), tables}

	var written []string

	for _, part := range parts {
		if len(part) == 0 {
			continue
		}

		if len(written) > 0 {
			written = append(written, "")
		}

		written = append(written, part...)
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

// quote makes a path safe for the shell that runs Claude Code's helper.
func quote(path string) string {
	if !strings.ContainsAny(path, " \t'\"\\$`") {
		return path
	}

	return "'" + strings.ReplaceAll(path, "'", `'\''`) + "'"
}

// Found reports whether Claude Code's own discovery would list a model. It
// keeps names that contain `claude` or `anthropic` and drops the rest.
func Found(name string) bool {
	lower := strings.ToLower(name)

	return strings.Contains(lower, "claude") || strings.Contains(lower, "anthropic")
}
