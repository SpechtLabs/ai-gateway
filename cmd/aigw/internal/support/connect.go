package support

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/client/admin"
	"github.com/spechtlabs/ai-gateway/pkg/client/gateway"
	"github.com/spechtlabs/ai-gateway/pkg/clients/setup"
	"github.com/spechtlabs/ai-gateway/pkg/identity/login"
)

// EnvGateway names the gateway for commands that weren't told one.
const EnvGateway = "AIGW_GATEWAY"

// Machine says where the person's files are. The Records of `aigw setup`
// go below XDG_CONFIG_HOME if that is set, and else where the operating
// system keeps settings.
func Machine(lookup setup.Lookup) (setup.Machine, humane.Error) {
	home, homeErr := os.UserHomeDir()
	if homeErr != nil {
		return setup.Machine{}, humane.Wrap(homeErr, "Your home directory is unknown.", "Set HOME.")
	}

	settings, chosen := lookup("XDG_CONFIG_HOME")
	if !chosen || !filepath.IsAbs(settings) {
		found, settingsErr := os.UserConfigDir()
		if settingsErr != nil {
			return setup.Machine{}, humane.Wrap(settingsErr, "The directory for settings is unknown.", "Set HOME.")
		}

		settings = found
	}

	return setup.Machine{Home: home, Lookup: lookup, State: filepath.Join(settings, "aigw", "setup.json")}, nil
}

// Gateway finds the gateway: the one the person named, the one in the
// environment, or the one they signed in for. Without any it returns nil.
func Gateway(named string, lookup setup.Lookup, store *login.Store) (*gateway.Client, humane.Error) {
	address := named
	if address == "" {
		address, _ = lookup(EnvGateway)
	}

	if address == "" && store != nil {
		// Whoever isn't signed in has no remembered gateway either.
		address, _, _ = store.Addresses()
	}

	if address == "" {
		return nil, nil
	}

	return gateway.New(address)
}

// NeedGateway finds the gateway like Gateway, for a command that can't go
// on without one. The error says what is missing: the sign-in, or only
// the address.
func NeedGateway(named string, lookup setup.Lookup, store *login.Store) (*gateway.Client, humane.Error) {
	client, clientErr := Gateway(named, lookup, store)
	if clientErr != nil || client != nil {
		return client, clientErr
	}

	if _, _, sessionErr := store.Addresses(); sessionErr != nil {
		return nil, sessionErr
	}

	return nil, humane.New("aigw doesn't know which gateway to use.",
		"Sign in with the address of your gateway, which remembers it: `aigw login https://ai.example.com`.",
		"Or pass `--gateway https://ai.example.com`, or set "+EnvGateway+".")
}

// Program returns the path coding agents should run for `aigw token`. It
// prefers the name on the PATH to the file behind it: package managers
// link a stable name to a directory with the version in it, and the
// stable name is the one that survives an update.
func Program() (string, humane.Error) {
	running, runningErr := os.Executable()
	if runningErr != nil {
		return "", humane.Wrap(runningErr, "The path of `aigw` is unknown.", "Run it by its full path.")
	}

	// Started as `../bin/aigw`, the path still has the dots in it.
	running = filepath.Clean(running)

	onPath, lookErr := exec.LookPath(filepath.Base(running))
	if lookErr != nil || !filepath.IsAbs(onPath) {
		return running, nil
	}

	mine, mineErr := os.Stat(running)
	theirs, theirsErr := os.Stat(onPath)

	if mineErr == nil && theirsErr == nil && os.SameFile(mine, theirs) {
		return onPath, nil
	}

	return running, nil
}

// Plan collects what `aigw setup` writes: the gateway, the version and path of this
// program, and with a token the models the person may use.
func Plan(ctx context.Context, client *gateway.Client, token, version string) (setup.Plan, humane.Error) {
	plan := setup.Plan{Gateway: client.Address(), Version: version}

	program, programErr := Program()
	if programErr != nil {
		return plan, programErr
	}

	plan.Program = program

	if token == "" {
		return plan, nil
	}

	models, modelsErr := client.Models(ctx, token)
	if modelsErr != nil {
		return plan, modelsErr
	}

	for _, model := range models {
		able := model.Capabilities

		plan.Models = append(plan.Models, setup.Model{
			Name: model.ID, Label: model.DisplayName, Description: model.Description, Context: model.ContextWindow, Output: model.MaxOutput, API: setup.Native(model.Formats),
			Vision: setup.Able(able, "vision"), PDF: setup.Able(able, "pdf"), Tools: setup.Able(able, "tools"), Reasoning: setup.Able(able, "reasoning"),
		})
	}

	return plan, nil
}

// Servers asks the gateway which MCP servers the person may use, for the
// Plan of `aigw setup`. The list comes from the admin API, which is at the
// address the gateway names for its web UI, or at the gateway's own.
func Servers(ctx context.Context, client *gateway.Client, token string) ([]setup.Server, humane.Error) {
	address := client.Address()
	if discovery, discoverErr := client.Discover(ctx); discoverErr == nil && discovery.Dashboard != "" {
		address = discovery.Dashboard
	}

	list, listErr := admin.New(address, func(context.Context) (string, humane.Error) { return token, nil }).ToolServers(ctx)
	if listErr != nil {
		return nil, humane.Wrap(listErr, "The gateway didn't say which MCP servers you may use.", "Run `aigw mcp list` to see what it answers.")
	}

	servers := make([]setup.Server, 0, len(list.Items))
	for _, server := range list.Items {
		servers = append(servers, setup.Server{Key: server.Key, URL: server.URL})
	}

	return servers, nil
}
