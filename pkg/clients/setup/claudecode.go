package setup

import (
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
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

	// claudeHeaders holds the headers Claude Code adds to its requests, a
	// line `Name: Value` for each.
	claudeHeaders = "ANTHROPIC_CUSTOM_HEADERS"

	// claudeEnv is the member with the variables Claude Code starts with.
	claudeEnv = "env"

	claudeTitle = "Claude Code's settings file"
)

// claudeCredentials are the variables whose value Claude Code sends in
// place of what the helper prints.
var claudeCredentials = []string{"ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_API_KEY"} //nolint:gochecknoglobals // An immutable table.

// claudeSetting is one value in the settings file.
type claudeSetting struct {
	name  string
	path  []string
	value string
}

// pickerRow is a row of Claude Code's model picker. It carries only fields
// Claude Code documents, because it drops a row it can't parse.
type pickerRow struct {
	Model       string `json:"model"`
	Label       string `json:"label,omitempty"`
	Description string `json:"description,omitempty"`
}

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
	file, openErr := OpenJSON(existing, claudeTitle)
	if openErr != nil {
		return nil, before, openErr
	}

	after := Record{Values: map[string]string{}}

	for _, setting := range claudeSettings(plan.Program, plan.Gateway) {
		if raw, replaced := displaced(file, setting, before); replaced {
			if after.Replaced == nil {
				after.Replaced = map[string]string{}
			}

			after.Replaced[setting.name] = raw
		}

		file.Set(setting.value, setting.path...)
		after.Values[setting.name] = setting.value
	}

	claudeSend(file, plan)

	// A credential under `env` is what a setup for another gateway leaves
	// behind. Claude Code would send it in place of the sign-in, so it
	// goes, and Remove puts it back.
	for _, credential := range claudeCredentials {
		raw, exists := file.Raw(claudeEnv, credential)
		if !exists {
			raw, exists = before.Replaced[credential]
		}

		if !exists {
			continue
		}

		if after.Replaced == nil {
			after.Replaced = map[string]string{}
		}

		after.Replaced[credential] = raw

		file.Remove(claudeEnv, credential)
	}

	others := slices.DeleteFunc(slices.Clone(plan.Models), func(model Model) bool { return Found(model.Name) })
	for _, model := range others {
		after.Models = append(after.Models, model.Name)
	}

	pick(file, others, before.Models)

	return file.Bytes(), after, nil
}

// Remove implements Client.
func (ClaudeCode) Remove(existing []byte, before Record) ([]byte, humane.Error) {
	file, openErr := OpenJSON(existing, claudeTitle)
	if openErr != nil {
		return nil, openErr
	}

	values := before.Values
	if len(values) == 0 {
		values = leftovers(file)
	}

	environment := file.Len(claudeEnv)

	// The header is the gateway's by its name, with or without a Record.
	claudeLine(file, "")

	for _, setting := range claudeSettings("", "") {
		wrote, known := values[setting.name]
		if current, isSet := file.String(setting.path...); !known || !isSet || current != wrote {
			continue
		}

		if raw, replaced := before.Replaced[setting.name]; replaced {
			file.SetRaw(raw, setting.path...)

			continue
		}

		file.Remove(setting.path...)
	}

	for _, credential := range claudeCredentials {
		if _, isSet := file.Raw(claudeEnv, credential); isSet {
			continue
		}

		if raw, replaced := before.Replaced[credential]; replaced {
			file.SetRaw(raw, claudeEnv, credential)
		}
	}

	if environment > 0 && file.Len(claudeEnv) == 0 {
		file.Remove(claudeEnv)
	}

	pick(file, nil, before.Models)

	return file.Bytes(), nil
}

// Check implements Client. Claude Code prefers a credential in the
// environment to the helper, and with a cloud provider selected it never
// asks the gateway. Apply takes a credential out of the settings; the
// shell is the person's to change.
func (ClaudeCode) Check(_ []byte, plan Plan, lookup Lookup) []Finding {
	var problems []Finding

	for _, variable := range claudeCredentials {
		if value, set := lookup(variable); set && value != "" {
			problems = append(problems, Finding{Severity: Problem, Text: variable + " is set in this shell, and Claude Code sends it in place of your sign-in at the gateway. Take it out of your shell's profile and open a new terminal."})
		}
	}

	for _, variable := range []string{"CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY"} {
		if value, set := lookup(variable); set && value != "" {
			problems = append(problems, Finding{Severity: Problem, Text: variable + " is set in this shell, so Claude Code talks to that cloud and not to the gateway. Take it out of your shell's profile and open a new terminal."})
		}
	}

	// An address in the shell that isn't the gateway is what an earlier
	// setup, for another gateway, leaves behind.
	if address, set := lookup(claudeAddress); set && address != "" && strings.TrimRight(address, "/") != strings.TrimRight(plan.Gateway, "/") {
		problems = append(problems, Finding{Severity: Note, Text: claudeAddress + " is set in this shell to " + address +
			", which is not this gateway. If it is left from an earlier setup, take it out of your shell's profile, so that no program talks to the old address."})
	}

	return problems
}

// claudeSettings lists what the gateway needs, in the order it is written.
func claudeSettings(program, gateway string) []claudeSetting {
	return []claudeSetting{
		{name: claudeHelper, path: []string{claudeHelper}, value: quote(program) + " token"},
		{name: claudeAddress, path: []string{claudeEnv, claudeAddress}, value: strings.TrimSuffix(gateway, "/")},
		{name: claudeLifetime, path: []string{claudeEnv, claudeLifetime}, value: fmt.Sprint(tokenLifetime)},
		// Claude Code asks the gateway for its models only with this.
		{name: claudeDiscovery, path: []string{claudeEnv, claudeDiscovery}, value: "1"},
	}
}

// claudeSend makes Claude Code send SetupHeader, for a plan with a version.
func claudeSend(file *JSONFile, plan Plan) {
	if value := plan.header(); value != "" {
		claudeLine(file, SetupHeader+": "+value)
	}
}

// claudeLine keeps the line for SetupHeader among the headers Claude Code
// sends, and takes it out for an empty line. The lines a person wrote stay,
// in their order. The value is a string in JSON with a line break between
// the headers, as Claude Code's documentation of the variable says.
func claudeLine(file *JSONFile, line string) {
	path := []string{claudeEnv, claudeHeaders}

	current, isSet := file.String(path...)
	if !isSet {
		if _, other := file.Raw(path...); other {
			return
		}
	}

	var lines []string

	placed := line == ""

	for written := range strings.SplitSeq(current, "\n") {
		name, _, _ := strings.Cut(written, ":")

		switch {
		case strings.TrimSpace(written) == "":
		case !strings.EqualFold(strings.TrimSpace(name), SetupHeader):
			lines = append(lines, written)
		case !placed:
			lines, placed = append(lines, line), true
		}
	}

	if !placed {
		lines = append(lines, line)
	}

	switch joined := strings.Join(lines, "\n"); joined {
	case current:
	case "":
		file.Remove(path...)
	default:
		file.Set(joined, path...)
	}
}

// displaced returns the value a setting takes the place of: one that is in
// the file and that no earlier run wrote. A value an earlier run displaced
// is carried on.
func displaced(file *JSONFile, setting claudeSetting, before Record) (string, bool) {
	raw, exists := file.Raw(setting.path...)
	current, isString := file.String(setting.path...)

	earlier, wrote := before.Values[setting.name]

	mine := isString && (current == setting.value || wrote && current == earlier)
	if exists && !mine {
		return raw, true
	}

	carried, was := before.Replaced[setting.name]

	return carried, was
}

// leftovers finds the gateway's settings without a Record: a helper that
// runs `aigw token`, and what was written together with it.
func leftovers(file *JSONFile) map[string]string {
	helper, isSet := file.String(claudeHelper)

	command := strings.Trim(strings.TrimSuffix(helper, " token"), `'"`)
	if !isSet || !strings.HasSuffix(helper, " token") || filepath.Base(command) != "aigw" {
		return nil
	}

	values := map[string]string{claudeHelper: helper}

	for _, setting := range claudeSettings("", "") {
		if current, has := file.String(setting.path...); has {
			values[setting.name] = current
		}
	}

	return values
}

// pick writes the rows of Claude Code's model picker. A row for one of the
// models keeps its place and gets the model's label and description. A row
// an earlier run wrote for a model that is gone leaves. Every other row
// stays, the person's own included.
func pick(file *JSONFile, models []Model, written []string) {
	options := []string{"modelPicker", "options"}
	removed := unpick(file, options, models, written)
	rows := map[string]int{}

	for position := range file.Len(options...) {
		if model, isSet := file.String(append(slices.Clone(options), strconv.Itoa(position), "model")...); isSet {
			rows[model] = position
		}
	}

	for _, model := range models {
		position, listed := rows[model.Name]
		if !listed {
			file.Append(pickerRow{Model: model.Name, Label: model.Label, Description: model.Description}, options...)

			continue
		}

		row := append(slices.Clone(options), strconv.Itoa(position))
		if model.Label != "" {
			file.Set(model.Label, append(slices.Clone(row), "label")...)
		}

		if model.Description != "" {
			file.Set(model.Description, append(slices.Clone(row), "description")...)
		}
	}

	if !removed {
		return
	}

	if file.Len(options...) == 0 {
		file.Remove(options...)
	}

	if file.Len("modelPicker") == 0 {
		file.Remove("modelPicker")
	}
}

// unpick takes out the rows an earlier run wrote for models that are gone,
// and reports whether there was one.
func unpick(file *JSONFile, options []string, models []Model, written []string) bool {
	removed := false

	for position := file.Len(options...) - 1; position >= 0; position-- {
		row := append(slices.Clone(options), strconv.Itoa(position))
		model, _ := file.String(append(slices.Clone(row), "model")...)

		if slices.Contains(written, model) && !slices.ContainsFunc(models, func(wanted Model) bool { return wanted.Name == model }) {
			file.Remove(row...)

			removed = true
		}
	}

	return removed
}

// quote makes a path safe for the shell that runs Claude Code's helper.
func quote(path string) string {
	if !strings.ContainsAny(path, " \t'\"\\$`&;()<>|*?~#") {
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
