package setup

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"
)

// ClaudeCode is Anthropic's Claude Code. It reads the gateway's models at
// every start, but keeps only names that contain `claude` or `anthropic`.
// The other models go into its model picker by name.
type ClaudeCode struct{}

var _ Client = ClaudeCode{}

// The settings Claude Code gets. The names are also the keys of the Record.
const (
	claudeHelper    = "apiKeyHelper"
	claudeAddress   = "ANTHROPIC_BASE_URL"
	claudeLifetime  = "CLAUDE_CODE_API_KEY_HELPER_TTL_MS"
	claudeDiscovery = "CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY"
)

// document is a settings file of Claude Code. It is a map, because every
// key this package doesn't know has to stay.
type document map[string]any

// Name implements Client.
func (ClaudeCode) Name() string { return "claude-code" }

// Title implements Client.
func (ClaudeCode) Title() string { return "Claude Code" }

// Path implements Client.
func (ClaudeCode) Path(home string, lookup Lookup) string {
	if moved, set := lookup("CLAUDE_CONFIG_DIR"); set && moved != "" {
		return filepath.Join(moved, "settings.json")
	}

	return filepath.Join(home, ".claude", "settings.json")
}

// Apply implements Client.
func (ClaudeCode) Apply(existing []byte, plan Plan, before Record) ([]byte, Record, humane.Error) {
	settings, readErr := readClaude(existing)
	if readErr != nil {
		return nil, before, readErr
	}

	environment, _ := settings["env"].(map[string]any)
	if environment == nil {
		environment = map[string]any{}
	}

	after := Record{Values: map[string]string{
		claudeHelper:   quote(plan.Program) + " token",
		claudeAddress:  strings.TrimSuffix(plan.Gateway, "/"),
		claudeLifetime: fmt.Sprint(tokenLifetime),
		// Claude Code asks the gateway for its models only with this.
		claudeDiscovery: "1",
	}}

	for name, value := range after.Values {
		if name == claudeHelper {
			settings[name] = value

			continue
		}

		environment[name] = value
	}

	settings["env"] = environment

	others := slices.DeleteFunc(slices.Clone(plan.Models), func(model Model) bool { return Found(model.Name) })
	for _, model := range others {
		after.Models = append(after.Models, model.Name)
	}

	pick(settings, others, before.Models)

	written, writeErr := writeClaude(settings)

	return written, after, writeErr
}

// Remove implements Client.
func (ClaudeCode) Remove(existing []byte, before Record) ([]byte, humane.Error) {
	settings, readErr := readClaude(existing)
	if readErr != nil {
		return nil, readErr
	}

	environment, _ := settings["env"].(map[string]any)

	for name, value := range before.Values {
		if name == claudeHelper {
			if settings[name] == value {
				delete(settings, name)
			}

			continue
		}

		if environment[name] == value {
			delete(environment, name)
		}
	}

	if environment != nil && len(environment) == 0 {
		delete(settings, "env")
	}

	pick(settings, nil, before.Models)

	return writeClaude(settings)
}

func readClaude(existing []byte) (document, humane.Error) {
	settings := document{}

	if len(bytes.TrimSpace(existing)) == 0 {
		return settings, nil
	}

	if decodeErr := json.Unmarshal(existing, &settings); decodeErr != nil {
		return nil, humane.Wrap(decodeErr, "Claude Code's settings file isn't valid JSON.", "Repair or remove the file, then run the command again.")
	}

	return settings, nil
}

func writeClaude(settings document) ([]byte, humane.Error) {
	encoded, encodeErr := json.MarshalIndent(settings, "", "  ")
	if encodeErr != nil {
		return nil, humane.Wrap(encodeErr, "The settings can't be written as JSON.", "Report this as a bug.")
	}

	return append(encoded, '\n'), nil
}

// pick writes the rows of Claude Code's model picker. A row for one of the
// models is replaced. A row an earlier run wrote for a model that is gone
// leaves. Every other row stays, the person's own included. The rows carry
// only fields Claude Code documents, because it drops a row it can't parse.
func pick(settings document, models []Model, written []string) {
	picker, _ := settings["modelPicker"].(map[string]any)
	current, _ := picker["options"].([]any)

	if len(models) == 0 && len(current) == 0 {
		return
	}

	options := slices.DeleteFunc(slices.Clone(current), func(option any) bool {
		entry, _ := option.(map[string]any)
		name, _ := entry["model"].(string)

		return slices.Contains(written, name) || slices.ContainsFunc(models, func(model Model) bool { return model.Name == name })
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

	if picker == nil {
		picker = map[string]any{}
	}

	picker["options"] = options
	if len(options) == 0 {
		delete(picker, "options")
	}

	settings["modelPicker"] = picker
	if len(picker) == 0 {
		delete(settings, "modelPicker")
	}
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
