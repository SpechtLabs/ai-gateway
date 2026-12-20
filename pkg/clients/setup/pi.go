package setup

import (
	"path/filepath"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"
)

// Pi is the terminal agent from pi.dev. Its `models.json` lists the gateway
// as a provider with the models the person may use, and a key that starts
// with `!`, which makes Pi run `aigw token` for every request.
//
// The format is in Pi's documentation, in the directory
// `packages/coding-agent/docs` of https://github.com/earendil-works/pi:
// `models.md` for the file, the provider and the three ways to write a key,
// `models-configuration.md` for every field, and `configuration.md` for the
// directory and the variable that moves it.
type Pi struct{}

var _ Client = Pi{}

const (
	piTitle = "Pi's models file"

	// piAPI is the chat completions API.
	piAPI = "openai-completions"

	// A model can name an API of its own: the Messages API, which Pi asks
	// for below `/v1` itself, and the Responses API.
	piMessages  = "anthropic-messages"
	piResponses = "openai-responses"

	// piLists is the member that holds the providers. Pi refuses a file
	// without it.
	piLists = "providers"
)

// Name implements Client.
func (Pi) Name() string { return "pi" }

// Title implements Client.
func (Pi) Title() string { return "Pi" }

// Path implements Client.
func (Pi) Path(home string, lookup Lookup) string {
	if moved, set := lookup("PI_CODING_AGENT_DIR"); set && moved != "" {
		return filepath.Join(moved, "models.json")
	}

	return filepath.Join(home, ".pi", "agent", "models.json")
}

// Apply implements Client.
func (Pi) Apply(existing []byte, plan Plan, before Record) ([]byte, Record, humane.Error) {
	file, openErr := OpenJSONC(existing, piTitle)
	if openErr != nil {
		return nil, before, openErr
	}

	entry := []string{piLists, provider}
	root := strings.TrimSuffix(plan.Gateway, "/")

	file.Set(gatewayTitle, append(entry, "name")...)
	file.Set(root+openAIPath, append(entry, "baseUrl")...)
	file.Set(piAPI, append(entry, "api")...)
	file.Set("!"+quoteFor(plan.Program)+" token", append(entry, "apiKey")...)

	// With this Pi sends the ID of its session in the header `session_id`,
	// by which the gateway groups the requests of one conversation.
	file.Set(true, append(entry, "compat", "sendSessionAffinityHeaders")...)
	file.Set("openai", append(entry, "compat", "sessionAffinityFormat")...)
	sendHeader(file, plan, append(entry, "headers")...)

	after := Record{Values: map[string]string{recorded: provider}}
	after.Models = modelRows(file, append(entry, "models"), "id", plan.Models, ledger{before: before, after: after.Values}, func(model Model) []field {
		fields := append([]field{{name: []string{"name"}, value: label(model)}}, native(model, piMessages, piResponses, "api")...)

		// Pi adds `/v1/messages` to the address itself, so a model with
		// the Messages API gets the address without `/v1`.
		switch model.API {
		case APIMessages:
			fields = append(fields, field{name: []string{"baseUrl"}, value: root})
		case APIResponses, APIChat:
			fields = append(fields, field{name: []string{"baseUrl"}, unset: []string{root}})
		}

		if model.Vision != nil {
			fields = append(fields, field{name: []string{"input"}, value: inputs(model, false, "text", "image"), guess: true})
		}

		if model.Reasoning != nil {
			fields = append(fields, field{name: []string{"reasoning"}, value: *model.Reasoning, guess: true})
		}

		if model.Context > 0 {
			fields = append(fields, field{name: []string{"contextWindow"}, value: model.Context})
		}

		if model.Output > 0 {
			fields = append(fields, field{name: []string{"maxTokens"}, value: model.Output})
		}

		return fields
	})

	return file.Bytes(), after, nil
}

// Remove implements Client. The entry is the gateway's by its name, so it
// leaves with or without a Record. `providers` stays, because Pi refuses a
// file without it, unless the file is one this package made.
func (Pi) Remove(existing []byte, before Record) ([]byte, humane.Error) {
	file, openErr := OpenJSONC(existing, piTitle)
	if openErr != nil {
		return nil, openErr
	}

	keep := 1
	if before.Created {
		keep = 0
	}

	takeOut(file, keep, piLists, provider)

	return file.Bytes(), nil
}

// Check implements Client. Pi prefers a key it saved itself to the one in
// this file, and this package doesn't read Pi's credentials.
func (Pi) Check([]byte, Plan, Lookup) []Finding {
	return nil
}

// quoteFor makes the path of this program safe in a command a shell runs.
func quoteFor(program string) string {
	return quote(filepath.ToSlash(program))
}
