package setup

import (
	"os"
	"path/filepath"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"
)

// KiloCode is Kilo Code, as a terminal program and as an extension of VS
// Code and JetBrains: from version 1.0 on all of them read the same file.
// It lists the gateway as a provider with the models the person may use.
//
// The format is in Kilo's documentation: the file and its place in
// https://kilo.ai/docs/getting-started/settings, the provider with `npm`,
// `options` and `models` in https://kilo.ai/docs/ai-providers/openai-compatible
// and the fields of a model in
// https://kilo.ai/docs/code-with-ai/agents/custom-models.
//
// Kilo has no setting that runs a command for the key. It reads a variable
// of its environment where the file says `{env:NAME}`, so the key in the
// file is that reference, and `aigw run -- kilo` starts Kilo with a fresh
// token in the variable.
type KiloCode struct{}

var _ Starter = KiloCode{}

const (
	kiloTitle = "Kilo Code's configuration file"

	// kiloPackage speaks the chat completions API.
	kiloPackage = "@ai-sdk/openai-compatible"

	// kiloLists is the member that holds the providers.
	kiloLists = "provider"

	// kiloKey makes Kilo read the token from the variable.
	kiloKey = "{env:" + TokenVariable + "}"
)

// Name implements Client.
func (KiloCode) Name() string { return "kilo" }

// Title implements Client.
func (KiloCode) Title() string { return "Kilo Code" }

// Variable implements Starter.
func (KiloCode) Variable() string { return TokenVariable }

// Binary implements Starter.
func (KiloCode) Binary() string { return "kilo" }

// Path implements Client.
func (KiloCode) Path(home string, lookup Lookup) string {
	return present(settingsDirectory(home, lookup, "kilo"), "kilo.jsonc", "kilo.json")
}

// Apply implements Client.
func (KiloCode) Apply(existing []byte, plan Plan, before Record) ([]byte, Record, humane.Error) {
	file, openErr := OpenJSONC(existing, kiloTitle)
	if openErr != nil {
		return nil, before, openErr
	}

	entry := []string{kiloLists, provider}

	file.Set(kiloPackage, append(entry, "npm")...)
	file.Set(gatewayTitle, append(entry, "name")...)
	file.Set(strings.TrimSuffix(plan.Gateway, "/")+openAIPath, append(entry, "options", "baseURL")...)
	file.Set(kiloKey, append(entry, "options", "apiKey")...)
	sendHeader(file, plan, append(entry, "options", "headers")...)

	after := Record{Values: map[string]string{recorded: provider}}
	after.Models = modelMembers(file, append(entry, "models"), plan.Models, before.Models, limits("context", "output"))

	return file.Bytes(), after, nil
}

// Remove implements Client. The entry is the gateway's by its name, so it
// leaves with or without a Record.
func (KiloCode) Remove(existing []byte, _ Record) ([]byte, humane.Error) {
	file, openErr := OpenJSONC(existing, kiloTitle)
	if openErr != nil {
		return nil, openErr
	}

	takeOut(file, 0, kiloLists, provider)

	return file.Bytes(), nil
}

// Check implements Client.
func (client KiloCode) Check(_ []byte, _ Plan, lookup Lookup) []Finding {
	findings := started(client, lookup, "In VS Code, start the editor the same way: `aigw run -- code`.")

	// Kilo before 1.0 kept its providers in another file and another
	// format, which this package doesn't write.
	if home, set := lookup("HOME"); set && home != "" {
		if _, statErr := os.Stat(filepath.Join(home, ".kilocode", "cli", "config.json")); statErr == nil {
			findings = append(findings, Finding{Severity: Note, Text: "This machine has the settings of a Kilo before version 1.0, in ~/.kilocode/cli/config.json, which that version alone reads. The gateway is written for Kilo 1.0 and later. Update Kilo: `kilo --version` shows yours."})
		}
	}

	return findings
}

// started says how to start a program that reads its token from the
// environment, unless this shell already is one `aigw run` started.
func started(client Starter, lookup Lookup, more string) []Finding {
	if value, set := lookup(client.Variable()); set && value != "" {
		return nil
	}

	text := client.Title() + " can't run a command for its token, so it reads the token from " + client.Variable() + " when it starts. " +
		"Start it with `aigw run -- " + client.Binary() + "`, which sets the variable, and again when the token has run out, which the gateway answers with 401."
	if more != "" {
		text += " " + more
	}

	return []Finding{{Severity: Note, Text: text}}
}
