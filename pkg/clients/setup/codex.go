package setup

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"
)

// Codex is OpenAI's Codex. It reads every model from the gateway and starts
// with the one the operator made its default, so its file names no model.
type Codex struct{}

var _ Tooled = Codex{}

const (
	// provider is the name of the gateway in Codex's file.
	provider = "aigw"

	// codexSelects is the key that says which provider Codex uses. It is
	// also the name of that setting in the Record.
	codexSelects = "model_provider"

	codexTable = "model_providers." + provider
	codexAuth  = codexTable + ".auth"

	// codexHeaders is the table of headers Codex sends to a provider.
	codexHeaders = "http_headers"
	codexTitle   = "Codex's configuration file"

	// codexServers is the table with the MCP servers, and codexHelper the
	// key of a server with the command for its headers. Codex runs it in a
	// shell, keeps the headers while it is connected, and runs it again
	// after a 401. Both are in https://developers.openai.com/codex/mcp.
	codexServers = "mcp_servers"
	codexHelper  = "http_headers_helper"
)

// codexResult is what the file has to say once Apply is done.
type codexResult struct {
	Selected  string `toml:"model_provider"`
	Providers map[string]struct {
		Address string `toml:"base_url"`
		Auth    struct {
			Command string `toml:"command"`
		} `toml:"auth"`
	} `toml:"model_providers"`
}

// ToolFile implements Tooled. Codex keeps its MCP servers in the same file.
func (Codex) ToolFile() Client { return nil }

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

// Apply implements Client.
func (Codex) Apply(existing []byte, plan Plan, before Record) ([]byte, Record, humane.Error) {
	file, openErr := OpenTOML(existing, codexTitle)
	if openErr != nil {
		return nil, before, openErr
	}

	selects := TOMLString(provider)
	address := strings.TrimSuffix(plan.Gateway, "/") + "/v1"
	after := Record{Values: map[string]string{codexSelects: selects}}

	// The provider the person used before comes back with Remove.
	if current, isSet := file.Value("", codexSelects); isSet && current != selects {
		after.Replaced = map[string]string{codexSelects: current}
	} else if earlier, was := before.Replaced[codexSelects]; was {
		after.Replaced = map[string]string{codexSelects: earlier}
	}

	file.Set("", codexSelects, selects)

	file.Set(codexTable, "name", `"AI gateway"`)
	file.Set(codexTable, "base_url", TOMLString(address))
	file.Set(codexTable, "wire_api", `"responses"`)

	// Without it, Codex has no web search for the newer GPT models. It asks
	// the provider's address for `alpha/search` then.
	file.Set(codexTable, "supports_standalone_web_search", "true")

	// Codex refuses a provider that has one of these next to `auth`.
	for _, other := range []string{"env_key", "experimental_bearer_token", "requires_openai_auth"} {
		file.Remove(codexTable, other)
	}

	file.Set(codexAuth, "command", TOMLString(plan.Program))
	file.Set(codexAuth, "args", `["token"]`)
	file.Set(codexAuth, "refresh_interval_ms", fmt.Sprint(tokenLifetime))

	// A person who wrote the headers on one line keeps them as they are:
	// the gateway works without its header.
	if _, inline := file.Value(codexTable, codexHeaders); !inline && plan.header() != "" {
		file.Set(codexTable+"."+codexHeaders, SetupHeader, TOMLString(plan.header()))
	}

	wanted, gone, names := plan.tools(before)
	after.Servers = names

	for _, name := range gone {
		file.RemoveTable(codexServers + "." + name)
	}

	for _, server := range wanted {
		file.Set(codexServers+"."+server.name, "url", TOMLString(server.address))
		file.Set(codexServers+"."+server.name, codexHelper, TOMLString(headersHelper(plan.Program)))
	}

	if checkErr := codexChecked(file, address, plan.Program); checkErr != nil {
		return nil, before, checkErr
	}

	return file.Bytes(), after, nil
}

// Remove implements Client. The gateway's tables are the gateway's by their
// name, so they leave with or without a Record.
func (Codex) Remove(existing []byte, before Record) ([]byte, humane.Error) {
	file, openErr := OpenTOML(existing, codexTitle)
	if openErr != nil {
		return nil, openErr
	}

	file.RemoveTable(codexTable)

	for _, name := range codexOwnServers(file, before) {
		file.RemoveTable(codexServers + "." + name)
	}

	if current, isSet := file.Value("", codexSelects); isSet && current == TOMLString(provider) {
		if earlier, was := before.Replaced[codexSelects]; was {
			file.Set("", codexSelects, earlier)
		} else {
			file.Remove("", codexSelects)
		}
	}

	if checkErr := file.Check(); checkErr != nil {
		return nil, checkErr
	}

	return file.Bytes(), nil
}

// Check implements Client. A profile that Codex starts with and that names
// its own provider wins over the provider this package selects, which is
// how a file left from another gateway looks. Codex asks only a gateway
// with HTTPS for its models; it works without the list, so that is a Note.
func (Codex) Check(written []byte, plan Plan, _ Lookup) []Finding {
	var findings []Finding

	var settings struct {
		Profile  string `toml:"profile"`
		Profiles map[string]struct {
			Provider string `toml:"model_provider"`
		} `toml:"profiles"`
	}

	if file, openErr := OpenTOML(written, codexTitle); openErr == nil && file.Decode(&settings) == nil {
		if other := settings.Profiles[settings.Profile].Provider; other != "" && other != provider {
			findings = append(findings, Finding{Severity: Problem, Text: fmt.Sprintf(
				"Codex starts with the profile %q, which names the provider %q, so it doesn't use the gateway. Delete `model_provider` from `[profiles.%s]` in Codex's config.toml, or the line `profile = %q`.",
				settings.Profile, other, settings.Profile, settings.Profile)})
		}
	}

	if !strings.HasPrefix(plan.Gateway, "https://") {
		findings = append(findings, Finding{Severity: Note, Text: "Codex asks a gateway for its models only over HTTPS, and " + plan.Gateway + " has none. Name the model yourself: `codex --model <name>`."})
	}

	return findings
}

// codexOwnServers names the MCP servers in the file that are the gateway's
// beyond doubt: those the Record names, and those with the prefix whose
// helper is `aigw mcp headers`.
func codexOwnServers(file *TOMLFile, before Record) []string {
	names := slices.Clone(before.Servers)

	var settings struct {
		Servers map[string]struct {
			Helper string `toml:"http_headers_helper"`
		} `toml:"mcp_servers"`
	}

	if file.Decode(&settings) != nil {
		return names
	}

	for _, name := range slices.Sorted(maps.Keys(settings.Servers)) {
		if strings.HasPrefix(name, serverPrefix) && ownHelper(settings.Servers[name].Helper) && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}

	return names
}

// codexChecked reads the edited file the way Codex will, and refuses a
// result that doesn't say what it should. That happens when the file
// defines the gateway in a form this package doesn't edit, such as an
// inline table.
func codexChecked(file *TOMLFile, address, program string) humane.Error {
	byHand := "Take everything named `" + codexTable + "` out of the file, then run the command again."

	var result codexResult
	if decodeErr := file.Decode(&result); decodeErr != nil {
		return humane.Wrap(decodeErr, "The gateway doesn't fit into "+codexTitle+" as it is written.", byHand, "Nothing was changed.")
	}

	entry := result.Providers[provider]
	if result.Selected != provider || entry.Address != address || entry.Auth.Command != program {
		return humane.New("The gateway doesn't fit into "+codexTitle+" as it is written.", byHand, "Nothing was changed.")
	}

	return nil
}
