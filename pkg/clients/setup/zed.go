package setup

import (
	"fmt"
	"path/filepath"
	"runtime"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"
)

// Zed is the editor from zed.dev. Its settings list the gateway as an
// OpenAI-compatible provider with the models the person may use.
//
// The format is in Zed's documentation: the file and its place in
// https://zed.dev/docs/configuring-zed, and `language_models` with
// `openai_compatible`, `api_url` and `available_models` in
// https://zed.dev/docs/ai/use-api-access, which also says where the key
// comes from: the keychain, or a variable named after the provider, here
// AIGW_API_KEY. Zed has no setting that runs a command for the key and
// tells people not to put one into the file, so `aigw run -- zed` starts
// Zed with a fresh token in the variable.
type Zed struct{}

var _ Starter = Zed{}

const (
	zedTitle = "Zed's settings file"

	// zedWindow is the context window Zed gets for a model the gateway
	// names none for. Zed refuses a model without the number; this is the
	// one its documentation uses in the example of a provider.
	zedWindow = 128_000
)

// Name implements Client.
func (Zed) Name() string { return "zed" }

// Title implements Client.
func (Zed) Title() string { return "Zed" }

// Variable implements Starter. Zed makes the name from the provider's.
func (Zed) Variable() string { return TokenVariable }

// Binary implements Starter.
func (Zed) Binary() string { return "zed" }

// Path implements Client. Zed follows XDG_CONFIG_HOME on Linux only; on
// macOS the file is below `.config` whatever the variable says.
func (Zed) Path(home string, lookup Lookup) string {
	switch runtime.GOOS {
	case "darwin":
		return filepath.Join(home, ".config", "zed", "settings.json")
	case "windows":
		if roaming, set := lookup("APPDATA"); set && roaming != "" {
			return filepath.Join(roaming, "Zed", "settings.json")
		}
	}

	if flatpak, set := lookup("FLATPAK_XDG_CONFIG_HOME"); set && filepath.IsAbs(flatpak) {
		return filepath.Join(flatpak, "zed", "settings.json")
	}

	return filepath.Join(settingsDirectory(home, lookup, "zed"), "settings.json")
}

// Apply implements Client.
func (Zed) Apply(existing []byte, plan Plan, before Record) ([]byte, Record, humane.Error) {
	file, openErr := OpenJSONC(existing, zedTitle)
	if openErr != nil {
		return nil, before, openErr
	}

	entry := zedEntry()

	file.Set(strings.TrimSuffix(plan.Gateway, "/")+openAIPath, append(entry, "api_url")...)

	sendHeader(file, plan, append(entry, "custom_headers")...)

	// Zed refuses a provider without the list, even an empty one.
	if _, listed := file.Raw(append(entry, "available_models")...); !listed {
		file.Set([]string{}, append(entry, "available_models")...)
	}

	after := Record{Values: map[string]string{recorded: provider}}
	after.Models = modelRows(file, append(entry, "available_models"), "name", plan.Models, before.Models, func(model Model) []field {
		fields := []field{{name: []string{"display_name"}, value: label(model)}, {name: []string{"max_tokens"}, value: zedContext(model), guess: model.Context <= 0}}
		if model.Output > 0 {
			fields = append(fields, field{name: []string{"max_output_tokens"}, value: model.Output})
		}

		return fields
	})

	return file.Bytes(), after, nil
}

// Remove implements Client. The entry is the gateway's by its name, so it
// leaves with or without a Record.
func (Zed) Remove(existing []byte, _ Record) ([]byte, humane.Error) {
	file, openErr := OpenJSONC(existing, zedTitle)
	if openErr != nil {
		return nil, openErr
	}

	takeOut(file, 0, zedEntry()...)

	return file.Bytes(), nil
}

// Check implements Client.
func (client Zed) Check(_ []byte, plan Plan, lookup Lookup) []Finding {
	findings := started(client, lookup, "Quit Zed first: a window that is open keeps the environment it started with.")

	var unknown []string

	for _, model := range plan.Models {
		if model.Context <= 0 {
			unknown = append(unknown, model.Name)
		}
	}

	if len(unknown) > 0 {
		findings = append(findings, Finding{Severity: Note, Text: fmt.Sprintf(
			"The gateway doesn't say how large the context window of %s is, and Zed needs a number, so the file says %d. Correct `max_tokens` in the file if you know better; `aigw setup` keeps your number.",
			strings.Join(unknown, ", "), zedWindow)})
	}

	return findings
}

func zedEntry() []string {
	return []string{"language_models", "openai_compatible", provider}
}

func zedContext(model Model) int64 {
	if model.Context > 0 {
		return model.Context
	}

	return zedWindow
}
