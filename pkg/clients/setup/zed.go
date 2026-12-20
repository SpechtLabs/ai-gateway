package setup

import (
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"unicode"

	humane "github.com/sierrasoftworks/humane-errors-go"
)

// Zed is the editor from zed.dev. Its settings list the gateway as an
// OpenAI-compatible provider with the models the person may use, and as an
// Anthropic-compatible provider with those of them that have the Messages
// API, so that Zed talks to them as it talks to Anthropic.
//
// The format is in Zed's documentation: the file and its place in
// https://zed.dev/docs/configuring-zed, and `language_models` with
// `openai_compatible`, `anthropic_compatible`, `api_url`, `custom_headers`
// and `available_models` in https://zed.dev/docs/ai/use-api-access, which
// also says where a key comes from: the keychain, or a variable named
// after the provider, here AIGW_API_KEY and AIGW_CLAUDE_API_KEY. Zed has no
// setting that runs a command for the key and tells people not to put one
// into the file, so `aigw run -- zed` starts Zed with a fresh token in the
// variables.
//
// `anthropic_compatible` is in Zed since version 1.8, whose first stable
// release is 1.8.2. Its release notes name it: "Added Anthropic-compatible
// provider support in settings". Zed 1.7.2 has no such member in its
// settings type and doesn't refuse members it doesn't know, so an older
// Zed reads the rest of the file as before.
type Zed struct{}

var _ Starter = Zed{}

const (
	zedTitle = "Zed's settings file"

	// zedWindow is the context window Zed gets for a model the gateway
	// names none for. Zed refuses a model without the number; this is the
	// one its documentation uses in the example of a provider.
	zedWindow = 128_000

	// zedClaude is the name of the gateway as a provider of the Messages
	// API. Zed ignores such a provider that has the name of one for the
	// OpenAI API, so it can't be `aigw` again.
	zedClaude = provider + "-claude"

	// zedAbilities is the member with what a model can do. Zed wants all
	// of an object's abilities once it is there.
	zedAbilities = "capabilities"

	zedModels = "available_models"
)

// Name implements Client.
func (Zed) Name() string { return "zed" }

// Title implements Client.
func (Zed) Title() string { return "Zed" }

// Variables implements Starter. Zed makes the names from the providers'.
func (Zed) Variables() []string {
	return []string{zedVariable(provider), zedVariable(zedClaude)}
}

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

	root := strings.TrimSuffix(plan.Gateway, "/")

	// A model the gateway says nothing about stays with the provider it is
	// listed at.
	there := append(zedMessages(), zedModels)
	native := func(model Model) bool {
		return model.API == APIMessages || model.API == "" && listed(file, there, "name", model.Name)
	}

	claude := slices.DeleteFunc(slices.Clone(plan.Models), func(model Model) bool { return !native(model) })
	others := slices.DeleteFunc(slices.Clone(plan.Models), native)

	after := Record{Values: map[string]string{recorded: provider}}
	book := ledger{before: before, after: after.Values}
	after.Models = zedBlock(file, plan, book, zedEntry(), root+openAIPath, others, zedOpenAI)

	// The models with the Messages API get a provider of their own, which
	// asks for them below `/v1` itself. Without such a model it leaves.
	if len(claude) == 0 {
		takeOut(file, 1, zedMessages()...)

		return file.Bytes(), after, nil
	}

	after.Models = append(after.Models, zedBlock(file, plan, book, zedMessages(), root, claude, zedAnthropic)...)

	return file.Bytes(), after, nil
}

// zedBlock writes one provider with its models.
func zedBlock(file *JSONFile, plan Plan, book ledger, entry []string, address string, models []Model, fields func(Model) []field) []string {
	file.Set(address, append(slices.Clone(entry), "api_url")...)
	sendHeader(file, plan, append(slices.Clone(entry), "custom_headers")...)

	// Zed refuses a provider without the list, even an empty one.
	list := append(slices.Clone(entry), zedModels)
	if _, listed := file.Raw(list...); !listed {
		file.Set([]string{}, list...)
	}

	return modelRows(file, list, "name", models, book, fields)
}

// zedShared are the fields of a model that both kinds of provider have.
func zedShared(model Model) []field {
	fields := []field{{name: []string{"display_name"}, value: label(model)}, {name: []string{"max_tokens"}, value: zedContext(model), guess: model.Context <= 0}}
	if model.Output > 0 {
		fields = append(fields, field{name: []string{"max_output_tokens"}, value: model.Output})
	}

	return fields
}

// zedOpenAI are the fields of a model at the provider for the OpenAI API.
// A model with the Responses API says that it has no chat completions. The
// other abilities are what the gateway knows and else Zed's own defaults,
// and a person may correct them.
func zedOpenAI(model Model) []field {
	fields := zedShared(model)

	// Zed takes these four together or not at all.
	if model.API == APIResponses || model.Tools != nil || model.Vision != nil {
		fields = append(fields,
			field{name: []string{zedAbilities, "tools"}, value: can(model.Tools, true), guess: true},
			field{name: []string{zedAbilities, "images"}, value: can(model.Vision, false), guess: true},
			field{name: []string{zedAbilities, "parallel_tool_calls"}, value: false, guess: true},
			field{name: []string{zedAbilities, "prompt_cache_key"}, value: false, guess: true},
		)
	}

	switch model.API {
	case APIResponses:
		fields = append(fields, field{name: []string{zedAbilities, "chat_completions"}, value: false})
	case APIChat:
		fields = append(fields, field{name: []string{zedAbilities, "chat_completions"}, value: true, instead: "false"})
	}

	return fields
}

// zedAnthropic are the fields of a model at the provider for the Messages
// API. With `prompt_caching` Zed marks what the provider should cache, as
// it does for Anthropic itself.
func zedAnthropic(model Model) []field {
	return append(zedShared(model),
		field{name: []string{zedAbilities, "tools"}, value: can(model.Tools, true), guess: true},
		field{name: []string{zedAbilities, "images"}, value: can(model.Vision, false), guess: true},
		field{name: []string{zedAbilities, "prompt_caching"}, value: true},
	)
}

// Remove implements Client. The entries are the gateway's by their names,
// so they leave with or without a Record.
func (Zed) Remove(existing []byte, _ Record) ([]byte, humane.Error) {
	file, openErr := OpenJSONC(existing, zedTitle)
	if openErr != nil {
		return nil, openErr
	}

	takeOut(file, 0, zedEntry()...)
	takeOut(file, 0, zedMessages()...)

	return file.Bytes(), nil
}

// Check implements Client.
func (client Zed) Check(written []byte, plan Plan, lookup Lookup) []Finding {
	findings := started(client, lookup, "Quit Zed first: a window that is open keeps the environment it started with.")

	// Zed has providers for the Messages API since version 1.8, whose
	// release notes name them, and this package can't ask Zed for its
	// version.
	if file, openErr := OpenJSONC(written, zedTitle); openErr == nil && file.Len(zedMessages()...) > 0 {
		findings = append(findings, Finding{Severity: Note, Text: "Zed lists the models of `" + zedClaude + "` from version 1.8 on. `zed --version` shows yours; an older Zed ignores them and shows the other models, so update it."})
	}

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

func zedMessages() []string {
	return []string{"language_models", "anthropic_compatible", zedClaude}
}

// zedVariable is the variable Zed reads the key of a provider from: the
// provider's name in capitals, its words joined by `_`, and `_API_KEY`.
// Zed's documentation has `my-gateway` with MY_GATEWAY_API_KEY and
// `Some Provider` with SOME_PROVIDER_API_KEY.
func zedVariable(name string) string {
	var text strings.Builder

	last := '_'

	for _, letter := range name + "_api_key" {
		switch {
		case unicode.IsLetter(letter) || unicode.IsDigit(letter):
			// A capital after a small letter starts a word.
			if unicode.IsUpper(letter) && unicode.IsLower(last) {
				text.WriteRune('_')
			}

			text.WriteRune(unicode.ToUpper(letter))
		case last != '_':
			letter = '_'

			text.WriteRune(letter)
		default:
			letter = '_'
		}

		last = letter
	}

	return text.String()
}

func zedContext(model Model) int64 {
	if model.Context > 0 {
		return model.Context
	}

	return zedWindow
}
