package setup

import (
	"slices"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"
)

// OpenCode is the terminal agent from opencode.ai. Its file lists the
// gateway as a provider of its own with the models the person may use, and
// an identity that runs `aigw token`, so the token renews by itself.
//
// The format is the one of OpenCode 2, as its documentation describes it:
// the file and its place in https://opencode.ai/docs/config/, `providers`
// with `package`, `settings` and `models` in
// https://opencode.ai/docs/providers/ and https://opencode.ai/docs/models/,
// and `identities` of the type `command` in
// https://opencode.ai/docs/enterprise/. OpenCode runs the command without
// a shell and keeps the token until 30 seconds before the `expires_at` it
// prints, which is what `aigw token --helper opencode` is for.
//
// A remote MCP server that names the identity gets the same token "instead
// of its own OAuth", as the page on enterprise says of
// `mcp.servers.<name>.identity`. The servers with `type` and `url` are in
// https://opencode.ai/docs/mcp-servers/.
type OpenCode struct{}

var _ Tooled = OpenCode{}

const (
	openCodeTitle = "OpenCode's configuration file"

	// openCodePackage speaks the chat completions API.
	openCodePackage = "@opencode/ai/providers/openai-compatible"

	// A model can name a package of its own. These two speak the Messages
	// API and the Responses API, with the same address and the same token.
	openCodeMessages  = "@opencode/ai/providers/anthropic-compatible"
	openCodeResponses = "@opencode/ai/providers/openai-compatible/responses"

	// openCodeIdentity is the member of a provider and of an MCP server
	// that names the identity whose token it sends.
	openCodeIdentity = "identity"

	// OpenCodeHelper is the value of `aigw token --helper` that prints what
	// OpenCode's identity reads.
	OpenCodeHelper = "opencode"
)

// ToolFile implements Tooled. OpenCode keeps its MCP servers in the same
// file.
func (OpenCode) ToolFile() Client { return nil }

// openCodeServers is the object with the MCP servers.
var openCodeServers = []string{"mcp", "servers"} //nolint:gochecknoglobals // An immutable table.

// Name implements Client.
func (OpenCode) Name() string { return "opencode" }

// Title implements Client.
func (OpenCode) Title() string { return "OpenCode" }

// Path implements Client. OPENCODE_CONFIG_DIR moves the directory; that
// variable is in OpenCode's source (`packages/util/src/global.ts`) and not
// in its documentation.
func (OpenCode) Path(home string, lookup Lookup) string {
	directory := settingsDirectory(home, lookup, "opencode")
	if moved, set := lookup("OPENCODE_CONFIG_DIR"); set && moved != "" {
		directory = moved
	}

	return present(directory, "opencode.jsonc", "opencode.json")
}

// Apply implements Client.
func (OpenCode) Apply(existing []byte, plan Plan, before Record) ([]byte, Record, humane.Error) {
	file, openErr := OpenJSONC(existing, openCodeTitle)
	if openErr != nil {
		return nil, before, openErr
	}

	identity := []string{"identities", provider}
	entry := []string{"providers", provider}

	file.Set("command", append(identity, "type")...)
	file.Set(gatewayTitle, append(identity, "name")...)
	setStrings(file, []string{plan.Program, "token", "--helper", OpenCodeHelper}, append(identity, "command")...)

	file.Set(gatewayTitle, append(entry, "name")...)
	file.Set(openCodePackage, append(entry, "package")...)
	file.Set(provider, append(entry, openCodeIdentity)...)
	file.Set(strings.TrimSuffix(plan.Gateway, "/")+openAIPath, append(entry, "settings", "baseURL")...)

	sendHeader(file, plan, append(entry, "headers")...)

	// A key next to the identity is never sent, and one that was written
	// for another gateway shouldn't lie around.
	file.Remove(append(entry, "settings", "apiKey")...)

	after := Record{Values: map[string]string{recorded: provider}}
	after.Models = modelMembers(file, append(entry, "models"), plan.Models, ledger{before: before, after: after.Values}, func(model Model) []field {
		return slices.Concat(limits("context", "output")(model), openCodeAbilities(model), native(model, openCodeMessages, openCodeResponses, "package"))
	})

	wanted, gone, names := plan.tools(before)
	after.Servers = names

	for _, name := range gone {
		takeOut(file, 0, append(slices.Clone(openCodeServers), name)...)
	}

	for _, server := range wanted {
		member := append(slices.Clone(openCodeServers), server.name)

		file.Set("remote", append(slices.Clone(member), "type")...)
		file.Set(server.address, append(slices.Clone(member), "url")...)
		file.Set(provider, append(slices.Clone(member), openCodeIdentity)...)
	}

	return file.Bytes(), after, nil
}

// Remove implements Client. The entries are the gateway's by their name, so
// they leave with or without a Record.
func (OpenCode) Remove(existing []byte, before Record) ([]byte, humane.Error) {
	file, openErr := OpenJSONC(existing, openCodeTitle)
	if openErr != nil {
		return nil, openErr
	}

	for _, name := range ownServers(file, before, openCodeServers, openCodeIdentity, func(identity string) bool { return identity == provider }) {
		takeOut(file, 0, append(slices.Clone(openCodeServers), name)...)
	}

	takeOut(file, 0, "providers", provider)
	takeOut(file, 0, "identities", provider)

	return file.Bytes(), nil
}

// Check implements Client. An OpenCode before 2.6 doesn't know identities,
// and this package can't ask the program for its version. A file in the
// format of OpenCode 1 keeps working next to the entries: OpenCode 2 reads
// both, each entry in its own format.
func (OpenCode) Check(written []byte, _ Plan, _ Lookup) []Finding {
	findings := []Finding{{Severity: Note, Text: "OpenCode runs `aigw token` for its token from version 2.6 on. `opencode --version` shows yours; update an older one, or take the entries out again with `aigw setup opencode --remove`."}}

	if file, openErr := OpenJSONC(written, openCodeTitle); openErr == nil && file.Len("provider") > 0 {
		findings = append(findings, Finding{Severity: Note, Text: "The file has providers in the format of OpenCode 1, under `provider`. They stay as they are, and the gateway is written in the format of OpenCode 2, under `providers`. OpenCode 2 reads both."})
	}

	return findings
}

// openCodeAbilities says what a model can do, where the gateway knows. The
// three members go together, as in OpenCode's own example; what the
// gateway doesn't know is what OpenCode assumes for a model it has no data
// for: tools, and text and images as input.
func openCodeAbilities(model Model) []field {
	if model.Tools == nil && model.Vision == nil && model.PDF == nil {
		return nil
	}

	return []field{
		{name: []string{"capabilities", "tools"}, value: can(model.Tools, true), guess: true},
		{name: []string{"capabilities", "input"}, value: inputs(model, true, "text", "image", "pdf"), guess: true},
		{name: []string{"capabilities", "output"}, value: []string{"text"}, guess: true},
	}
}

// limits returns the fields of a model for the programs that take the
// limits as an object named `limit`. They want both numbers or none.
func limits(context, output string) func(Model) []field {
	return func(model Model) []field {
		fields := []field{{name: []string{"name"}, value: label(model)}}
		if model.Context > 0 && model.Output > 0 {
			fields = append(fields, field{name: []string{"limit", context}, value: model.Context}, field{name: []string{"limit", output}, value: model.Output})
		}

		return fields
	}
}
